package store

import "testing"

// An agent's first write provisions it as a user, and its name can sort ahead
// of every person's. A request that names nobody is still the person's: /myself
// answered "Claude Code" on a tracker whose owner's name starts with M.
func TestDefaultUserIsNeverAnAgent(t *testing.T) {
	st := New(Options{})
	st.EnsureActor("person:mina", "Mina", "atlassian")
	st.EnsureActor("claude:0099eb07", "Claude Code", "")
	st.EnsureActor("claude:00d20cf6", "Claude Code", "")
	if u := st.DefaultUser(); u.AccountID != "person:mina" {
		t.Fatalf("DefaultUser = %s (%s), want the person", u.AccountID, u.DisplayName)
	}
}

// Two people with one name: the answer must not change between requests.
func TestDefaultUserIsStableAcrossSameNames(t *testing.T) {
	st := New(Options{})
	for _, slug := range []string{"person:c", "person:a", "person:b"} {
		st.EnsureActor(slug, "Mina", "atlassian")
	}
	for range 20 {
		if u := st.DefaultUser(); u.AccountID != "person:a" {
			t.Fatalf("DefaultUser = %s, want person:a every time", u.AccountID)
		}
	}
}

// A tracker only agents have written to has no person to name.
func TestDefaultUserWithOnlyAgents(t *testing.T) {
	st := New(Options{})
	st.EnsureActor("claude:0099eb07", "Claude Code", "")
	if u := st.DefaultUser(); u.AccountType == "agent" {
		t.Fatalf("DefaultUser = %s, an agent", u.AccountID)
	}
}
