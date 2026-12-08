package testutil

import (
	"os"
	"path/filepath"
	"regexp"
	"testing"
)

var postgresImageRef = regexp.MustCompile(`postgres:[\w.-]+@sha256:[0-9a-f]{64}`)

// Dependabot bumps the Postgres image in compose.yaml only, so this keeps the
// CI service container and the integration-test container on the same digest.
func TestPostgresImageMatchesAcrossFiles(t *testing.T) {
	files := []string{"compose.yaml", ".github/workflows/ci.yml", "internal/testutil/postgres.go"}
	refs := map[string]string{}
	for _, name := range files {
		src, err := os.ReadFile(filepath.Join("..", "..", filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		found := postgresImageRef.FindAllString(string(src), -1)
		if len(found) != 1 {
			t.Fatalf("%s: found %d pinned postgres image references, want 1: %q", name, len(found), found)
		}
		refs[name] = found[0]
	}
	want := refs["compose.yaml"]
	for _, name := range files[1:] {
		if refs[name] != want {
			t.Errorf("%s uses %s but compose.yaml uses %s; copy the image reference from compose.yaml (which Dependabot updates) into %s", name, refs[name], want, name)
		}
	}
}
