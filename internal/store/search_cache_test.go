package store

import (
	"path/filepath"
	"testing"

	"github.com/midagedev/issuetap/internal/fixtures"
)

// Search keeps the decoded issues between calls (searchIssuesLocked). These
// are the two ways that cache could answer with yesterday's rows.

func searchCacheStore(t *testing.T, path string) *Store {
	t.Helper()
	st, err := Open(Options{Seed: 1, PersistPath: path})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func searchTotal(t *testing.T, st *Store, q string) int {
	t.Helper()
	_, n, err := st.Search(q, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestSearchSeesThisProcessWrite(t *testing.T) {
	st := New(Options{Seed: 1})
	if err := st.Apply(fixtures.Doc{
		Projects: []fixtures.Project{{Key: "CCH", Name: "Cache"}},
		Issues:   []fixtures.Issue{{Key: "CCH-1", Summary: "first", Project: "CCH"}},
	}); err != nil {
		t.Fatal(err)
	}
	if n := searchTotal(t, st, "project = CCH"); n != 1 {
		t.Fatalf("before the write: %d issues, want 1", n)
	}
	if _, err := st.CreateIssue(map[string]any{
		"project": map[string]any{"key": "CCH"}, "summary": "second",
	}, ""); err != nil {
		t.Fatal(err)
	}
	if n := searchTotal(t, st, "project = CCH"); n != 2 {
		t.Fatalf("after a write in this process: %d issues, want 2", n)
	}
	if err := st.UpdateIssue("CCH-1", map[string]any{"summary": "renamed"}, nil, ""); err != nil {
		t.Fatal(err)
	}
	got, _, err := st.Search("key = CCH-1", 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Summary != "renamed" {
		t.Fatalf("after an edit in this process: search still serves the old summary (%d hits)", len(got))
	}
}

// The persist file is one working copy shared by every process that opened
// it — a serve and a CLI verb, typically. The second store here stands in for
// the other process: it has its own connection and its own cache.
func TestSearchSeesAnotherProcessWrite(t *testing.T) {
	path := filepath.Join(t.TempDir(), "issuetap.db")
	a := searchCacheStore(t, path)
	if err := a.Apply(fixtures.Doc{
		Projects: []fixtures.Project{{Key: "CCH", Name: "Cache"}},
		Issues:   []fixtures.Issue{{Key: "CCH-1", Summary: "first", Project: "CCH"}},
	}); err != nil {
		t.Fatal(err)
	}
	b := searchCacheStore(t, path)
	if n := searchTotal(t, a, "project = CCH"); n != 1 {
		t.Fatalf("a, before: %d issues, want 1", n)
	}
	if n := searchTotal(t, b, "project = CCH"); n != 1 {
		t.Fatalf("b, before: %d issues, want 1", n)
	}
	if _, err := b.CreateIssue(map[string]any{
		"project": map[string]any{"key": "CCH"}, "summary": "written by the other process",
	}, ""); err != nil {
		t.Fatal(err)
	}
	if n := searchTotal(t, a, "project = CCH"); n != 2 {
		t.Fatalf("a, after b wrote: %d issues, want 2 — a's cache did not notice the other connection's commit", n)
	}
}
