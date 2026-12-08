package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestNewResourceNaming(t *testing.T) {
	tests := []struct {
		in                   string
		pascal, snake, table string
	}{
		{"Order", "Order", "order", "orders"},
		{"OrderItem", "OrderItem", "order_item", "order_items"},
		{"order-item", "OrderItem", "order_item", "order_items"},
		{"Category", "Category", "category", "categories"},
		{"Address", "Address", "address", "addresses"},
		{"Day", "Day", "day", "days"},
		{"Box", "Box", "box", "boxes"},
		{"HTTPRoute", "HTTPRoute", "http_route", "http_routes"},
		{"userID", "UserID", "user_id", "user_ids"},
	}
	for _, tt := range tests {
		got := newResource(tt.in)
		if got.Pascal != tt.pascal || got.Snake != tt.snake || got.Table != tt.table {
			t.Errorf("newResource(%q) = %s/%s/%s, want %s/%s/%s", tt.in, got.Pascal, got.Snake, got.Table, tt.pascal, tt.snake, tt.table)
		}
	}
	for _, bad := range []string{"!!!", "", "1st", "_"} {
		if newResource(bad).Snake != "" {
			t.Errorf("newResource(%q) should produce an empty resource", bad)
		}
	}
}

func TestNextMigrationVersion(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"00001_init.sql", "00007_add_things.sql", "embed.go", "notes.txt"} {
		if err := os.WriteFile(filepath.Join(dir, name), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	got, err := nextMigrationVersion(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != "00008" {
		t.Fatalf("next version = %s, want 00008", got)
	}
}

func TestArticle(t *testing.T) {
	for word, want := range map[string]string{
		"order": "an", "item": "an", "address": "an", "widget": "a", "category": "a",
		"user": "a", "user_profile": "a", "unit": "a", "uuid": "a", "euro": "a", "one_time_code": "a",
		"update": "an", "umbrella": "an", "hour": "an", "honest_review": "an", "house": "a", "": "a",
	} {
		if got := article(word); got != want {
			t.Errorf("article(%q) = %q, want %q", word, got, want)
		}
	}
}

func TestNewResourceWords(t *testing.T) {
	for _, tt := range []struct{ in, words, plural, a string }{
		{"OrderItem", "order item", "order items", "an"},
		{"User", "user", "users", "a"},
		{"Category", "category", "categories", "a"},
	} {
		got := newResource(tt.in)
		if got.Words != tt.words || got.PluralWords != tt.plural || got.A != tt.a {
			t.Errorf("newResource(%q) = %q/%q/%q, want %q/%q/%q", tt.in, got.Words, got.PluralWords, got.A, tt.words, tt.plural, tt.a)
		}
	}
}
