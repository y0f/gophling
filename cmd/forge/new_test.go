package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRewriteProject(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		"go.mod":            "module " + moduleName + "\n",
		"tools/go.mod":      "module " + scaffoldToolsModule + "\n",
		"tools/lint/go.mod": "module " + scaffoldToolsModule + "/lint\n",
		"cmd/api/main.go":   "import \"" + moduleName + "/internal/config\"\n",
		"README.md":         "# gophling\n\n<!-- forge:scaffold -->\nbadges\n<!-- /forge:scaffold -->\n\n## Start\n",
		".golangci.yml":     "rules:\n  # forge:scaffold\n  - path: cmd/forge/new\\.go\n  # /forge:scaffold\n  - path: other\n",
		"compose.yaml":      "name: forge\n",
		"SECURITY.md":       "text.\n<!-- forge:scaffold -->\npromise\n<!-- /forge:scaffold -->\n\n## H\n",
		"LICENSE":           "MIT License\n\nCopyright (c) 2026 y0f\n\nPermission\n",
		"assets/logo.bin":   "gophling\x00binary",
		// Scaffold-only files.
		"CHANGELOG.md":                                "scaffold releases\n",
		"docs/assets/gophling.png":                    "\x00png",
		"cmd/forge/new.go":                            "package main\n",
		"cmd/forge/new_test.go":                       "package main\n",
		"cmd/forge/generator_test.go":                 "package main\n",
		"cmd/forge/parity_test.go":                    "package main\n",
		"cmd/forge/templates/journey_test.go.tmpl":    "{{.Module}}\n",
		".github/workflows/dependabot-auto-merge.yml": "on: pull_request\n",
	})
	if err := rewriteProject(root, "example.com/team/shop/v3", 2027); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"go.mod":            "module example.com/team/shop/v3\n",
		"tools/go.mod":      "module example.com/team/shop/tools\n",
		"tools/lint/go.mod": "module example.com/team/shop/tools/lint\n",
		"cmd/api/main.go":   "import \"example.com/team/shop/v3/internal/config\"\n",
		"README.md":         "# shop\n\n## Start\n",
		".golangci.yml":     "rules:\n  - path: other\n",
		"SECURITY.md":       "text.\n\n## H\n",
		"LICENSE":           "MIT License\n\nCopyright (c) 2026 y0f\nCopyright (c) 2027 team\n\nPermission\n",
		"assets/logo.bin":   "gophling\x00binary",
	}
	for name, content := range want {
		got, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != content {
			t.Errorf("%s = %q, want %q", name, got, content)
		}
	}
	compose, err := os.ReadFile(filepath.Join(root, "compose.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(compose), "name: shop-") || len(compose) != len("name: shop-")+12+1 {
		t.Errorf("compose name = %q", compose)
	}
	for _, gone := range scaffoldOnly {
		if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(gone))); !os.IsNotExist(err) {
			t.Errorf("%s should be removed: %v", gone, err)
		}
	}
}

func TestRewriteProjectRejectsOtherModule(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{"go.mod": "module example.com/other\n"})
	if err := rewriteProject(root, "example.com/team/shop", 2027); err == nil {
		t.Fatal("rewrote a checkout of another module")
	}
}

func TestComposeProjectName(t *testing.T) {
	a, b := composeProjectName("example.com/team/api"), composeProjectName("example.com/other/api")
	if !strings.HasPrefix(a, "api-") || a == b {
		t.Fatalf("names %q and %q must start with the project and differ by module", a, b)
	}
	if got := composeProjectName("example.com/team/v2"); !strings.HasPrefix(got, "team-") {
		t.Fatalf("a major-version suffix is not the project name: %q", got)
	}
	long := composeProjectName("example.com/team/" + strings.Repeat("a", 23) + "-tail")
	if !strings.HasPrefix(long, strings.Repeat("a", 23)+"-") || len(long) != 23+1+12 {
		t.Fatalf("a long name is cut to 24 characters without a trailing dash: %q", long)
	}
	if got := composeProjectName("example.com/team/My.App"); !strings.HasPrefix(got, "my-app-") {
		t.Fatalf("got %q, want a lowercase slug", got)
	}
}

func TestAddCopyright(t *testing.T) {
	license := "Copyright (c) 2026 y0f\n\nPermission\n"
	for module, owner := range map[string]string{
		"github.com/acme/app":    "acme",
		"github.com/acme/app/v2": "acme",
		"example.com/app":        "example.com",
	} {
		want := "Copyright (c) 2026 y0f\nCopyright (c) 2027 " + owner + "\n\nPermission\n"
		if got := addCopyright(license, module, 2027); got != want {
			t.Errorf("%s: got %q, want %q", module, got, want)
		}
	}
	if got := addCopyright("No notice here\n", "github.com/acme/app", 2027); got != "No notice here\n" {
		t.Errorf("a license without a notice changed: %q", got)
	}
}

func TestValidateModule(t *testing.T) {
	for _, ok := range []string{"github.com/you/app", "example.com/a/b/v2", "example.com/a.b", "example.com/a/console", "example.com/a/com0"} {
		if err := validateModule(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		"", "app", "github.com", "Example.com/a", "example.com/a b",
		"example.com/a/..", "example.com/./a", "example.com/a.", "example.com/a/v1", "example.com/a/v0",
		"example.com/.app", "example.com/a/.hidden", "example.com/a/..b", "example.com/a/b./c",
		"example.com/a/con", "example.com/a/NUL.txt", "example.com/a/com1",
	} {
		if validateModule(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestVersionRef(t *testing.T) {
	for version, want := range map[string]string{
		"":                                     "",
		"(devel)":                              "",
		"v2.2.0":                               "v2.2.0",
		"v2.2.0+dirty":                         "v2.2.0",
		"v2.2.1-0.20261208120000-abcdef123456": "abcdef123456",
		"v2.2.1-0.20261208120000-abcdef123456+dirty": "abcdef123456",
		"v0.0.0-20261208120000-abcdef123456":         "abcdef123456",
	} {
		if got := versionRef(version); got != want {
			t.Errorf("versionRef(%q) = %q, want %q", version, got, want)
		}
	}
}

func TestRunNewRejectsBadArguments(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"-module", "example.com/a/b"},
		{"dir"},
		{"dir", "-module", "nope"},
		{"dir", "-module", "example.com/a/b", "extra"},
		{"dir", "-module", "example.com/a/b", "-ref", "--upload-pack=x"},
	} {
		if err := runNew(args); err == nil {
			t.Errorf("runNew(%q) accepted", args)
		}
	}
}

// scaffoldRepo commits a minimal scaffold in two tagged versions and returns
// its directory.
func scaffoldRepo(t *testing.T) string {
	t.Helper()
	source := t.TempDir()
	commit := func(readme, tag string) {
		writeFiles(t, source, map[string]string{
			"go.mod":         "module " + moduleName + "\n",
			"README.md":      readme,
			".gitattributes": "* text=auto eol=lf\n",
		})
		for _, args := range [][]string{
			{"add", "--all"},
			{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", tag},
			{"-c", "tag.gpgSign=false", "tag", tag},
		} {
			if err := git(t.Context(), source, args...); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := git(t.Context(), source, "init", "--quiet"); err != nil {
		t.Fatal(err)
	}
	commit("# gophling one\n", "v1.0.0")
	commit("# gophling two\n", "v2.0.0")
	return source
}

func TestNewProject(t *testing.T) {
	source := scaffoldRepo(t)
	// A user whose default branch is master still gets main.
	t.Setenv("GIT_CONFIG_COUNT", "1")
	t.Setenv("GIT_CONFIG_KEY_0", "init.defaultBranch")
	t.Setenv("GIT_CONFIG_VALUE_0", "master")
	for ref, readme := range map[string]string{"": "# shop two\n", "v1.0.0": "# shop one\n", "HEAD~1": "# shop one\n"} {
		dest := filepath.Join(t.TempDir(), "nested", "shop")
		if err := newProject(t.Context(), dest, "example.com/team/shop", ref, source); err != nil {
			t.Fatalf("ref %q: %v", ref, err)
		}
		got, err := os.ReadFile(filepath.Join(dest, "README.md"))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != readme {
			t.Errorf("ref %q: README = %q, want %q", ref, got, readme)
		}
		// A fresh repository: files staged, no commits, no scaffold history.
		if _, err := gitOutput(t.Context(), dest, "rev-parse", "--verify", "--quiet", "HEAD"); err == nil {
			t.Errorf("ref %q: the project has commits", ref)
		}
		if staged, err := gitOutput(t.Context(), dest, "diff", "--cached", "--name-only"); err != nil || !strings.Contains(staged, "go.mod") {
			t.Errorf("ref %q: files not staged: %q, %v", ref, staged, err)
		}
		if head, err := gitOutput(t.Context(), dest, "symbolic-ref", "HEAD"); err != nil || head != "refs/heads/main" {
			t.Errorf("ref %q: HEAD = %q, %v, want refs/heads/main", ref, head, err)
		}
	}
}

func TestNewProjectRefusesExistingAndCleansUp(t *testing.T) {
	source := scaffoldRepo(t)
	parent := t.TempDir()
	existing := filepath.Join(parent, "taken")
	if err := os.Mkdir(existing, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := newProject(t.Context(), existing, "example.com/team/shop", "", source); err == nil {
		t.Fatal("overwrote an existing directory")
	}
	if err := newProject(t.Context(), filepath.Join(parent, "shop"), "example.com/team/shop", "no-such-tag", source); err == nil {
		t.Fatal("accepted a missing ref")
	}
	// An interrupt cancels the context: git stops and the stage is removed.
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := newProject(cancelled, filepath.Join(parent, "shop"), "example.com/team/shop", "", source); err == nil {
		t.Fatal("a cancelled run succeeded")
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != "taken" {
		t.Fatalf("a failed run left files behind: %v", entries)
	}
}
