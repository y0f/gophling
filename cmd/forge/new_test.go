package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRewriteProject(t *testing.T) {
	root := t.TempDir()
	files := map[string]string{
		"go.mod":                         "module " + moduleName + "\n",
		"tools/go.mod":                   "module " + scaffoldToolsModule + "\n",
		"tools/lint/go.mod":              "module " + scaffoldToolsModule + "/lint\n",
		"cmd/api/main.go":                "import \"" + moduleName + "/internal/config\"\n",
		"README.md":                      "# gophling\n\n<!-- forge:scaffold -->\nbadges\n<!-- /forge:scaffold -->\n\n## Start\n",
		"deployments/docker-compose.yml": "name: forge\n",
		"LICENSE":                        "MIT License\n\nCopyright (c) 2026 y0f\n\nPermission\n",
		"CHANGELOG.md":                   "scaffold releases\n",
		"docs/assets/gophling.png":       "\x00png",
	}
	for name, content := range files {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := rewriteProject(root, "example.com/team/shop/v3", 2027); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"go.mod":            "module example.com/team/shop/v3\n",
		"tools/go.mod":      "module example.com/team/shop/tools\n",
		"tools/lint/go.mod": "module example.com/team/shop/tools/lint\n",
		"cmd/api/main.go":   "import \"example.com/team/shop/v3/internal/config\"\n",
		"README.md":         "# shop\n\n## Start\n",
		"LICENSE":           "MIT License\n\nCopyright (c) 2026 y0f\nCopyright (c) 2027 team\n\nPermission\n",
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
	compose, err := os.ReadFile(filepath.Join(root, "deployments", "docker-compose.yml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(compose), "name: shop-") || len(compose) != len("name: shop-")+12+1 {
		t.Errorf("compose name = %q", compose)
	}
	for _, gone := range []string{"CHANGELOG.md", "docs/assets"} {
		if _, err := os.Stat(filepath.Join(root, gone)); !os.IsNotExist(err) {
			t.Errorf("%s should be removed: %v", gone, err)
		}
	}
}

func TestRewriteProjectRejectsOtherModule(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.com/other\n"), 0o600); err != nil {
		t.Fatal(err)
	}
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
}

func TestValidateModule(t *testing.T) {
	for _, ok := range []string{"github.com/you/app", "example.com/a/b/v2"} {
		if err := validateModule(ok); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{"", "app", "github.com", "Example.com/a", "example.com/a b"} {
		if validateModule(bad) == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

func TestNewProjectFromLocalSource(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	source := t.TempDir()
	for name, content := range map[string]string{
		"go.mod":         "module " + moduleName + "\n",
		"README.md":      "# gophling\n",
		".gitattributes": "* text=auto eol=lf\n",
	} {
		if err := os.WriteFile(filepath.Join(source, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "--quiet"},
		{"add", "--all"},
		{"-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "scaffold"},
	} {
		if err := git(source, args...); err != nil {
			t.Fatal(err)
		}
	}
	dest := filepath.Join(t.TempDir(), "shop")
	if err := newProject(dest, "example.com/team/shop", "", source); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dest, "go.mod"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "module example.com/team/shop\n" {
		t.Fatalf("go.mod = %q", got)
	}
	if _, err := os.Stat(filepath.Join(dest, ".git")); err != nil {
		t.Fatalf("project has no fresh repository: %v", err)
	}
	if err := newProject(dest, "example.com/team/shop", "", source); err == nil {
		t.Fatal("overwrote an existing directory")
	}
}
