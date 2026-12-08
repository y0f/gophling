//go:build generator

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

// TestGeneratedProjects runs the user journey: forge new from a commit of this
// working tree, then many resources, then the checks and integration tests.
// Run with -tags generator and Docker or FORGE_TEST_DATABASE_URL for Postgres.
// Tool bootstrap may download the pinned toolchain.
func TestGeneratedProjects(t *testing.T) {
	_, source, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	scaffold := t.TempDir()
	files := strings.Split(strings.TrimSpace(generatorCommand(t, root, "git", "ls-files", "--cached", "--others", "--exclude-standard")), "\n")
	for _, name := range files {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		src, err := os.ReadFile(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue // deleted but not yet staged
		}
		if err != nil {
			t.Fatal(err)
		}
		dst := filepath.Join(scaffold, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, src, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	generatorCommand(t, scaffold, "git", "init", "--quiet")
	generatorCommand(t, scaffold, "git", "add", "--all")
	generatorCommand(t, scaffold, "git", "-c", "user.name=Generator Fixture", "-c", "user.email=generator-fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "test: scaffold fixture")

	// A major-version suffix exercises the module and tools path rewrite.
	module := "example.com/generator/shop/v2"
	dir := filepath.Join(t.TempDir(), "shop")
	generatorCommand(t, root, "go", "run", "./cmd/forge", "new", dir, "-module", module, "-source", scaffold, "-ref", "HEAD")
	generatorCommand(t, dir, "git", "diff", "--cached", "--check")
	// git grep exits 1 when nothing matches, which is the passing case. The
	// patterns are split so this file does not match itself after the rename.
	grep := exec.Command("git", "grep", "-n", "-I", "-e", "goph"+"ling", "-e", "forge:"+"scaffold")
	grep.Dir = dir
	if out, err := grep.CombinedOutput(); err == nil || len(out) != 0 {
		t.Fatalf("scaffold names left in the project (%v):\n%s", err, out)
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "check")
	for _, resource := range []string{"Order", "Category", "Api", "Http", "Idempotency", "Store", "AuditTest", "InvoiceLinux", "Reference", "Value", strings.Repeat("A", 53)} {
		generatorCommand(t, dir, "go", "run", "./cmd/forge", "add", "resource", resource, "-no-generate")
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "generate")
	grader, err := render("journey_test.go.tmpl", resource{Module: module, Idempotency: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd/api/generated_journey_test.go"), grader, 0o600); err != nil {
		t.Fatal(err)
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "check")
	generatorCommand(t, dir, "go", "test", "-tags", "integration", "-count=1", "./cmd/api")
}

func generatorCommand(t *testing.T, dir, name string, args ...string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s %s: %v\n%s", name, strings.Join(args, " "), err, out)
	}
	return string(out)
}
