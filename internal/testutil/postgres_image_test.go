package testutil

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var postgresImageRef = regexp.MustCompile(`postgres:[\w.-]+@sha256:[0-9a-f]{64}`)

// Dependabot bumps the Postgres image in compose.yaml only, so this keeps the
// CI service container and the integration-test container on the same digest.
func TestPostgresImageMatchesAcrossFiles(t *testing.T) {
	read := func(name string) (string, error) {
		src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		return string(src), err
	}
	compose, err := read("compose.yaml")
	if err != nil {
		t.Fatal(err)
	}
	want := postgresImageRef.FindString(compose)
	if want == "" {
		t.Fatal("compose.yaml: no pinned postgres image reference")
	}
	// ci.yml is optional: a project need not live on GitHub.
	for name, required := range map[string]bool{"compose.yaml": true, "internal/testutil/postgres.go": true, ".github/workflows/ci.yml": false} {
		src, err := read(name)
		if !required && errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		found := postgresImageRef.FindAllString(src, -1)
		if required && len(found) == 0 {
			t.Errorf("%s: no pinned postgres image reference", name)
		}
		for _, ref := range found {
			if ref != want {
				t.Errorf("%s uses %s but compose.yaml uses %s; copy the image reference from compose.yaml (which Dependabot updates) into %s", name, ref, want, name)
			}
		}
	}
}
