package store

// gadak GDK-1967. On an embedded workspace the persist file is the
// original record an installed release still needs, so an embedder must
// be able to say "do not move this file forward": Open with
// RefuseForwardMigration refuses a lower stamp before any write. These
// tests are that contract — the refusal is typed, the file is untouched,
// and everything the flag does not cover keeps today's behaviour.

import (
	"database/sql"
	"errors"
	"os"
	"strings"
	"testing"
)

// readUserVersion reads the stamp the way a foreign build would: a raw
// connection, PRAGMA, nothing else.
func readUserVersion(t *testing.T, path string) int {
	t.Helper()
	db, err := sql.Open("sqlite", persistDSN(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	return v
}

// The refusal happens before any write: no migration, no pre-migration
// copy, the stamp a release build wrote is still what the file says. The
// same file migrates as always once the flag is off.
func TestRefusedForwardMigrationLeavesTheFileAlone(t *testing.T) {
	path := persistDBPath(t)
	writeV1Persist(t, path, map[string][]byte{"70001": []byte("bytes a release build must still find")})

	_, err := Open(Options{Seed: 1, PersistPath: path, RefuseForwardMigration: true})
	var ref *PersistForwardRefusedError
	if !errors.As(err, &ref) {
		t.Fatalf("a refused forward migration must be a *PersistForwardRefusedError, got %v", err)
	}
	if ref.Path != path || ref.Have != 1 || ref.Want != persistSchemaVersion {
		t.Errorf("refusal = {Path: %q, Have: %d, Want: %d}, want {%q, 1, %d}",
			ref.Path, ref.Have, ref.Want, path, persistSchemaVersion)
	}
	if v := readUserVersion(t, path); v != 1 {
		t.Fatalf("user_version %d after the refusal, want 1 — the refusal wrote to the file", v)
	}
	if _, err := os.Stat(backupPath(path, 2)); err == nil {
		t.Errorf("a refused migration took a pre-migration copy anyway: %s", backupPath(path, 2))
	}

	// Without the flag the same file still migrates — today's behaviour,
	// unchanged.
	st, err := Open(Options{Seed: 1, PersistPath: path})
	if err != nil {
		t.Fatalf("opening without the flag must still migrate: %v", err)
	}
	defer st.Close()
	var ver int
	if err := st.db.QueryRow(`PRAGMA user_version`).Scan(&ver); err != nil {
		t.Fatal(err)
	}
	if ver != persistSchemaVersion {
		t.Errorf("user_version %d after an unflagged open, want %d", ver, persistSchemaVersion)
	}
}

// The refusal covers only the backward direction. A brand-new file never
// belonged to a release (it is created at head), a persist already at
// head opens normally, and a newer stamp keeps its own refusal — the one
// that names the upgrade path.
func TestRefusalFlagSparesNewHeadAndNewerFiles(t *testing.T) {
	path := persistDBPath(t)
	st, err := Open(Options{Seed: 1, PersistPath: path, RefuseForwardMigration: true})
	if err != nil {
		t.Fatalf("a missing persist must be created at head even under the refusal flag: %v", err)
	}
	if err := st.Close(); err != nil {
		t.Fatal(err)
	}
	if v := readUserVersion(t, path); v != persistSchemaVersion {
		t.Fatalf("a persist created under the flag is stamped %d, want %d", v, persistSchemaVersion)
	}

	st2, err := Open(Options{Seed: 1, PersistPath: path, RefuseForwardMigration: true})
	if err != nil {
		t.Fatalf("a persist at this build's head must open normally under the flag: %v", err)
	}
	st2.Close()

	newer := persistDBPath(t)
	writeVersionedDB(t, newer, persistSchemaVersion+1)
	_, err = Open(Options{Seed: 1, PersistPath: newer, RefuseForwardMigration: true})
	var ref *PersistForwardRefusedError
	if errors.As(err, &ref) {
		t.Fatalf("a newer persist is the version refusal, not an embedder refusal: %v", err)
	}
	if err == nil || !strings.Contains(err.Error(), "newer") {
		t.Fatalf("a newer persist keeps today's refusal, got %v", err)
	}
}
