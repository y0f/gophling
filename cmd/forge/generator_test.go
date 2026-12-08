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

// TestGeneratedProjects runs the user journey: forge new on a copy of this
// working tree, then many resources, the checks and the integration tests. Run
// with -tags generator and Docker or FORGE_TEST_DATABASE_URL; tool bootstrap
// may download the pinned toolchain. forge new leaves this file out of
// projects, whose own resources could collide with the names added here.
func TestGeneratedProjects(t *testing.T) {
	_, source, _, _ := runtime.Caller(0)
	root := filepath.Clean(filepath.Join(filepath.Dir(source), "../.."))
	scaffold := copyWorkingTree(t, root)
	// A major-version suffix exercises the module and tools path rewrite.
	module := "example.com/generator/shop/v2"
	dir := filepath.Join(t.TempDir(), "shop")
	generatorCommand(t, root, "go", "run", "./cmd/forge", "new", dir, "-module", module, "-source", scaffold, "-ref", "HEAD")
	generatorCommand(t, dir, "git", "diff", "--cached", "--check")
	// git grep exits 1 when nothing matches, which is the passing case.
	grep := exec.Command("git", "grep", "-n", "-I", "-e", "gophling", "-e", "forge:scaffold")
	grep.Dir = dir
	if out, err := grep.CombinedOutput(); err == nil || len(out) != 0 {
		t.Fatalf("scaffold names left in the project (%v):\n%s", err, out)
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "check")
	for _, resource := range []string{"Order", "Category", "Api", "Http", "Idempotency", "Store", "AuditTest", "InvoiceLinux", "Reference", "Value", strings.Repeat("A", 53)} {
		generatorCommand(t, dir, "go", "run", "./cmd/forge", "add", "resource", resource, "-no-generate")
	}
	// Projects may delete internal/outbox and internal/idempotency, and forge
	// then generates without them. Generate those variants here, so the
	// checks below compile them and the journey exercises them.
	t.Chdir(dir)
	for _, variant := range []struct {
		name                string
		outbox, idempotency bool
	}{{"Note", false, false}, {"Ticket", false, true}, {"Label", true, false}} {
		res := newResource(variant.name)
		res.Outbox, res.Idempotency = variant.outbox, variant.idempotency
		if err := addResource(res, false); err != nil {
			t.Fatalf("add %s: %v", variant.name, err)
		}
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "generate")
	idempotent := hasPackageSources(filepath.Join(dir, "internal", "idempotency"))
	grader, err := render("journey_test.go.tmpl", resource{Module: module, Idempotency: idempotent})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "cmd/api/generated_journey_test.go"), grader, 0o600); err != nil {
		t.Fatal(err)
	}
	generatorCommand(t, dir, "go", "run", "./cmd/dev", "check")
	// Two packages at a time: many Postgres containers starting together are
	// flaky on Docker Desktop.
	generatorCommand(t, dir, "go", "test", "-tags", "integration", "-count=1", "-p=2", "./cmd/api", "./internal/modules/...")
}

// copyWorkingTree copies the tracked and untracked files of root into a new
// Git repository with one commit, as forge new and dev check expect.
func copyWorkingTree(t *testing.T, root string) string {
	t.Helper()
	dir := t.TempDir()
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
		dst := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(dst), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, src, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	generatorCommand(t, dir, "git", "init", "--quiet")
	generatorCommand(t, dir, "git", "add", "--all")
	generatorCommand(t, dir, "git", "-c", "user.name=Generator Fixture", "-c", "user.email=generator-fixture@example.invalid", "-c", "commit.gpgsign=false", "commit", "--quiet", "-m", "test: fixture")
	return dir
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
