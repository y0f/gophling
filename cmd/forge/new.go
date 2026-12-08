// forge new creates a project from the scaffold. This file is scaffold-only:
// forge new deletes it from the copy, so projects keep only add resource.

package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"syscall"
	"time"
)

const (
	scaffoldRepository  = "github.com/y0f/gophling"
	scaffoldName        = "gophling"
	scaffoldToolsModule = "github.com/y0f/gophling/tools"
	newUsage            = "forge new <dir> -module <path> [-ref <tag-or-commit>] [-source <git-url-or-path>]"
)

// scaffoldOnly describes the scaffold itself, not a project made from it.
var scaffoldOnly = []string{
	"CHANGELOG.md",
	"cmd/forge/generator_test.go",
	"cmd/forge/new.go",
	"cmd/forge/new_test.go",
	"cmd/forge/parity_test.go",
	"cmd/forge/templates/journey_test.go.tmpl",
	"docs/assets",
	".github/workflows/dependabot-auto-merge.yml",
}

func init() {
	commands["new"] = runNew
	usage = "usage: " + newUsage + "\n       " + strings.TrimPrefix(usage, "usage: ")
}

func runNew(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: " + newUsage)
	}
	flags := flag.NewFlagSet("forge new", flag.ContinueOnError)
	module := flags.String("module", "", "module path, for example github.com/you/app")
	ref := flags.String("ref", launcherRef(), "scaffold tag or commit; defaults to the version of this forge")
	source := flags.String("source", "https://"+scaffoldRepository, "scaffold repository")
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return fmt.Errorf("unexpected arguments: %s", strings.Join(flags.Args(), " "))
	}
	if err := validateModule(*module); err != nil {
		return err
	}
	if strings.HasPrefix(*ref, "-") || strings.ContainsAny(*ref, "\x00\r\n") {
		return errors.New("invalid -ref")
	}
	// Ctrl+C cancels the git commands instead of ending forge, so the staging
	// directory is still removed.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return newProject(ctx, args[0], *module, *ref, *source)
}

func newProject(ctx context.Context, dir, module, ref, source string) (err error) {
	dest, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err := mustNotExist(dest); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	// Build next to the destination and rename at the end, so a failure never
	// leaves a half-made project behind.
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".forge-new-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	project := filepath.Join(stage, "project")

	if err := clone(ctx, source, ref, project); err != nil {
		return err
	}
	revision, err := gitOutput(ctx, project, "rev-parse", "--short=12", "HEAD")
	if err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(project, ".git")); err != nil {
		return err
	}
	if err := rewriteProject(project, module, time.Now().Year()); err != nil {
		return err
	}
	if err := git(ctx, project, "init", "--quiet"); err != nil {
		return err
	}
	// The workflows run on main whatever the user's default branch is.
	// symbolic-ref works before the first commit and on Git older than 2.28,
	// which lacks init --initial-branch.
	if err := git(ctx, project, "symbolic-ref", "HEAD", "refs/heads/main"); err != nil {
		return err
	}
	if err := git(ctx, project, "add", "--all"); err != nil {
		return err
	}
	// Checked again: something may have taken the name while we worked.
	if err := mustNotExist(dest); err != nil {
		return err
	}
	if err := os.Rename(project, dest); err != nil {
		return err
	}
	fmt.Printf(`Created %s from %s at %s.
The files are staged in a new Git repository; review them and commit. Next:
  cd %s
  go run ./cmd/dev bootstrap
  go run ./cmd/dev check
`, dest, source, revision, dir)
	return nil
}

func mustNotExist(path string) error {
	_, err := os.Lstat(path)
	switch {
	case err == nil:
		return fmt.Errorf("%s already exists", path)
	case errors.Is(err, os.ErrNotExist):
		return nil
	default:
		return err
	}
}

var releaseTagRe = regexp.MustCompile(`^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z.-]+)?$`)

// clone fetches only the release when ref is a release tag. Any other ref, a
// commit or an expression such as HEAD~1, needs the history, so it clones in
// full and checks out afterwards.
func clone(ctx context.Context, source, ref, dir string) error {
	if releaseTagRe.MatchString(ref) {
		return git(ctx, "", "clone", "--quiet", "--depth", "1", "--branch", ref, "--", source, dir)
	}
	if err := git(ctx, "", "clone", "--quiet", "--", source, dir); err != nil {
		return err
	}
	if ref == "" {
		return nil
	}
	return git(ctx, dir, "checkout", "--quiet", "--detach", ref)
}

// rewriteProject turns a scaffold checkout in dir into a project for module.
// All access goes through an os.Root, so a symlink in the checkout cannot
// lead a read or write outside it.
func rewriteProject(dir, module string, year int) (err error) {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	goMod, err := root.ReadFile("go.mod")
	if err != nil {
		return err
	}
	if modulePath(goMod) != moduleName {
		return fmt.Errorf("scaffold module is not %s; use the forge from the same release (-ref)", moduleName)
	}
	for _, p := range scaffoldOnly {
		if err := root.RemoveAll(p); err != nil {
			return err
		}
	}
	names := strings.NewReplacer(
		scaffoldToolsModule, unversionedModule(module)+"/tools",
		moduleName, module,
		scaffoldName, projectName(module),
	)
	return fs.WalkDir(root.FS(), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		src, err := root.ReadFile(name)
		if err != nil {
			return err
		}
		if bytes.IndexByte(src, 0) >= 0 {
			return nil // binary
		}
		out := stripScaffoldBlocks(string(src))
		switch name {
		case "compose.yaml":
			out = composeName.ReplaceAllString(out, "${1}"+composeProjectName(module))
		case "LICENSE":
			out = addCopyright(out, module, year)
		}
		out = names.Replace(out)
		if out == string(src) {
			return nil
		}
		return root.WriteFile(name, []byte(out), 0o600)
	})
}

// Scaffold-only text sits between these markers, as Markdown comments or as
// # comments in YAML. Both forms occupy whole lines.
var scaffoldBlocks = []*regexp.Regexp{
	regexp.MustCompile(`(?ms)^[ \t]*<!-- forge:scaffold -->.*?<!-- /forge:scaffold -->[ \t]*(?:\n|\z)`),
	regexp.MustCompile(`(?ms)^[ \t]*# forge:scaffold\n.*?^[ \t]*# /forge:scaffold[ \t]*(?:\n|\z)`),
}

// stripScaffoldBlocks removes the lines of each block. A block between two
// blank lines leaves one of them, not both.
func stripScaffoldBlocks(src string) string {
	for _, re := range scaffoldBlocks {
		for {
			loc := re.FindStringIndex(src)
			if loc == nil {
				break
			}
			before, after := src[:loc[0]], src[loc[1]:]
			if (before == "" || strings.HasSuffix(before, "\n\n")) && strings.HasPrefix(after, "\n") {
				after = after[1:]
			}
			src = before + after
		}
	}
	return src
}

var composeName = regexp.MustCompile(`(?m)^(name:[ \t]*)forge[ \t]*$`)

// composeProjectName gives every project its own Compose name, so two projects
// on one machine never share a database volume.
func composeProjectName(module string) string {
	slug := strings.Trim(regexp.MustCompile(`[^a-z0-9_-]+`).ReplaceAllString(strings.ToLower(projectName(module)), "-"), "-_")
	if len(slug) > 24 {
		slug = strings.TrimRight(slug[:24], "-_")
	}
	if slug == "" {
		slug = "app"
	}
	digest := sha256.Sum256([]byte(module))
	return fmt.Sprintf("%s-%x", slug, digest[:6])
}

var copyrightLine = regexp.MustCompile(`(?m)^Copyright \(c\) \d{4} [^\r\n]+$`)

// addCopyright keeps the scaffold's notice, as the MIT license requires, and
// adds one for the project's owner: the path element after the host, or the
// host for a two-element path.
func addCopyright(license, module string, year int) string {
	parts := strings.Split(unversionedModule(module), "/")
	owner := parts[0]
	if len(parts) > 2 {
		owner = parts[1]
	}
	notices := copyrightLine.FindAllStringIndex(license, -1)
	if len(notices) == 0 {
		return license
	}
	end := notices[len(notices)-1][1]
	return license[:end] + fmt.Sprintf("\nCopyright (c) %d %s", year, owner) + license[end:]
}

var (
	modulePathRe     = regexp.MustCompile(`^[a-z0-9][a-z0-9.\-]*\.[a-z]+(/[A-Za-z0-9._\-]+)+$`)
	majorSuffixRe    = regexp.MustCompile(`^v(?:[2-9]|[1-9][0-9]+)$`)
	pseudoRevisionRe = regexp.MustCompile(`[.-][0-9]{14}-([0-9a-f]{12})$`)
)

func validateModule(module string) error {
	if !modulePathRe.MatchString(module) {
		return errors.New("-module must look like host.tld/owner/name")
	}
	// The rules of golang.org/x/mod/module.CheckPath that the pattern leaves
	// out: no element starts or ends with a dot or is a Windows device name.
	elems := strings.Split(module, "/")
	for _, elem := range elems[1:] {
		if strings.HasPrefix(elem, ".") || strings.HasSuffix(elem, ".") || windowsDeviceName(elem) {
			return fmt.Errorf("-module has an invalid path element %q", elem)
		}
	}
	if last := elems[len(elems)-1]; last == "v0" || last == "v1" {
		return errors.New("-module may end in a major version only from v2 on")
	}
	return nil
}

// windowsDeviceName reports whether elem, up to its first dot, is a name
// Windows reserves for a device, such as con or com1.
func windowsDeviceName(elem string) bool {
	name, _, _ := strings.Cut(strings.ToLower(elem), ".")
	switch name {
	case "con", "prn", "aux", "nul":
		return true
	}
	return len(name) == 4 && (strings.HasPrefix(name, "com") || strings.HasPrefix(name, "lpt")) && name[3] >= '1' && name[3] <= '9'
}

// unversionedModule drops a major-version suffix: example.com/a/app/v2 is app.
func unversionedModule(module string) string {
	if majorSuffixRe.MatchString(path.Base(module)) {
		return path.Dir(module)
	}
	return module
}

func projectName(module string) string { return path.Base(unversionedModule(module)) }

// launcherRef is the scaffold version this forge was run at, so
// `go run .../cmd/forge@v2.2.0 new` copies v2.2.0 rather than main.
func launcherRef() string {
	if info, ok := debug.ReadBuildInfo(); ok {
		return versionRef(info.Main.Version)
	}
	return ""
}

// versionRef turns a module version into a git ref: a tag, or the commit of a
// pseudo-version. Build metadata such as +dirty is not part of either.
func versionRef(version string) string {
	version, _, _ = strings.Cut(version, "+")
	if version == "" || version == "(devel)" {
		return ""
	}
	if m := pseudoRevisionRe.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return version
}

func git(ctx context.Context, dir string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...) //#nosec G204 G702 -- git without a shell; the source and ref are user input by design
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func gitOutput(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...) //#nosec G204 -- fixed git operations
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}
