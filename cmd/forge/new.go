package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime/debug"
	"strings"
	"time"
)

// forge new clones the scaffold into a fresh directory and renames it. The
// file deletes itself from the copy, so projects keep only `add resource`.

const (
	scaffoldRepository  = "github.com/y0f/gophling"
	scaffoldName        = "gophling"
	scaffoldToolsModule = "github.com/y0f/gophling/tools"
)

// scaffoldOnly describes the scaffold itself, not a project made from it.
var scaffoldOnly = []string{
	"CHANGELOG.md",
	"cmd/forge/new.go",
	"cmd/forge/new_test.go",
	"docs/assets",
	".github/workflows/dependabot-auto-merge.yml",
}

func init() {
	commands["new"] = runNew
	usage = "usage: forge new <dir> -module <path> [-ref <tag-or-commit>] | forge add resource <Name>"
}

func runNew(args []string) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New("usage: forge new <dir> -module <path> [-ref <tag-or-commit>] [-source <git-url-or-path>]")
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
	return newProject(args[0], *module, *ref, *source)
}

func newProject(dir, module, ref, source string) (err error) {
	dest, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("%s already exists", dest)
	}
	// Build next to the destination and rename at the end, so a failure never
	// leaves a half-made project behind.
	stage, err := os.MkdirTemp(filepath.Dir(dest), ".forge-new-*")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(stage)) }()
	project := filepath.Join(stage, "project")

	if err := git("", "clone", "--quiet", "--", source, project); err != nil {
		return err
	}
	if ref != "" {
		if err := git(project, "checkout", "--quiet", "--detach", ref); err != nil {
			return err
		}
	}
	revision, err := gitOutput(project, "rev-parse", "HEAD")
	if err != nil {
		return err
	}
	if err := os.RemoveAll(filepath.Join(project, ".git")); err != nil {
		return err
	}
	if err := rewriteProject(project, module, time.Now().Year()); err != nil {
		return err
	}
	if err := git(project, "init", "--quiet"); err != nil {
		return err
	}
	if err := git(project, "add", "--all"); err != nil {
		return err
	}
	if err := os.Rename(project, dest); err != nil {
		return err
	}
	fmt.Printf(`Created %s from %s@%s.
Next:
  cd %s
  go run ./cmd/dev bootstrap
  go run ./cmd/dev check
`, dest, scaffoldRepository, revision[:min(12, len(revision))], dir)
	return nil
}

// rewriteProject turns a scaffold checkout in dir into a project for module.
// All access goes through an os.Root, so a symlink in the checkout cannot
// lead a read or write outside it.
func rewriteProject(dir, module string, year int) (err error) {
	if projectModuleAt(dir) != moduleName {
		return fmt.Errorf("scaffold module is not %s; use the forge from the same release (-ref)", moduleName)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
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
		case "deployments/docker-compose.yml":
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

var scaffoldBlock = regexp.MustCompile(`(?s)<!-- forge:scaffold -->.*?<!-- /forge:scaffold -->\n*`)

// stripScaffoldBlocks removes Markdown that only describes the scaffold.
func stripScaffoldBlocks(src string) string {
	return scaffoldBlock.ReplaceAllString(src, "")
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
// adds one for the project's owner.
func addCopyright(license, module string, year int) string {
	owner := module
	if _, rest, ok := strings.Cut(module, "/"); ok {
		owner, _, _ = strings.Cut(rest, "/")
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
	pseudoRevisionRe = regexp.MustCompile(`[.-][0-9]{14}-([0-9a-f]{12})(?:\+incompatible)?$`)
)

func validateModule(module string) error {
	if !modulePathRe.MatchString(module) {
		return errors.New("-module must look like host.tld/owner/name")
	}
	return nil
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
	info, ok := debug.ReadBuildInfo()
	if !ok || info.Main.Version == "" || info.Main.Version == "(devel)" {
		return ""
	}
	if m := pseudoRevisionRe.FindStringSubmatch(info.Main.Version); m != nil {
		return m[1]
	}
	return info.Main.Version
}

func git(dir string, args ...string) error {
	cmd := exec.Command("git", args...) //#nosec G204 G702 -- git without a shell; the source and ref are user input by design
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return nil
}

func gitOutput(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...) //#nosec G204 -- fixed git operations
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out)), nil
}
