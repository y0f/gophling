//go:build integration

package widget

import (
	"context"
	"strings"
	"testing"

	"github.com/y0f/gophling/v2/internal/testutil"
)

// 00005 rebuilds the list index on a table that already holds rows; the rows
// must survive and the index must gain the id tie-breaker.
func TestListIndexMigrationKeepsExistingRows(t *testing.T) {
	t.Parallel()
	pool, migrateRest := testutil.NewDBAtVersion(t, 4)
	ctx := context.Background()
	if _, err := pool.Exec(ctx, "INSERT INTO widgets (name) VALUES ('first'), ('second')"); err != nil {
		t.Fatal(err)
	}

	migrateRest(t)

	var count int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM widgets").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 2 {
		t.Errorf("widgets = %d after the migration, want 2", count)
	}
	var definition string
	if err := pool.QueryRow(ctx, "SELECT indexdef FROM pg_indexes WHERE indexname = 'widgets_created_at_idx'").Scan(&definition); err != nil {
		t.Fatal(err)
	}
	if want := "(created_at DESC, id DESC)"; !strings.Contains(definition, want) {
		t.Errorf("index = %s, want it on %s", definition, want)
	}
}
