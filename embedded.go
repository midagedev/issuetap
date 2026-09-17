package issuetap

// The public embedding surface lives in this file. It wraps the internal
// api/store constructors so an external Go program can run issuetap
// in-process without importing anything under internal/.

import (
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"time"

	"github.com/midagedev/issuetap/internal/api"
	"github.com/midagedev/issuetap/internal/config"
	"github.com/midagedev/issuetap/internal/dialect"
	"github.com/midagedev/issuetap/internal/fixtures"
	"github.com/midagedev/issuetap/internal/locale"
	"github.com/midagedev/issuetap/internal/store"
)

// EmbeddedConfig is everything an embedding program can set. Every field
// is optional; zero values give the same defaults as `issuetap serve`.
//
// Load order at startup: when PersistPath names an existing SQLite state
// file, that file is the initial graph (it is a later state of whatever
// fixture the run started from) and the fixture fields are skipped.
// Otherwise FixturePath, then FixtureBytes, seeds the graph and the DB
// is created at PersistPath. A PersistPath that is legacy YAML is refused
// (pass it as FixturePath). Locale, when non-empty, wins over a fixture's
// `locale:` field.
type EmbeddedConfig struct {
	Seed         int64  // determinism seed (0 → 1)
	Locale       string // "" | en | ko | ja | de
	Dialect      string // "" | cloud | dc
	ContextPath  string // DC context path, e.g. /jira
	Email        string // accepted Basic user ("" = any)
	Token        string // accepted secret ("" = any non-empty)
	FixturePath  string // YAML/JSON fixture file to seed from
	FixtureBytes []byte // fixture contents when FixturePath is empty
	PersistPath  string // on-disk SQLite state file (see store.Options)
	BlobDir      string // attachment bytes directory ("" → <dir(PersistPath)>/blobs)
	// MaxAttachmentBytes caps one upload; 0 takes the 1 GiB default,
	// negative removes the cap. Over the cap is a 413, never a truncation.
	MaxAttachmentBytes int64
	PersistDebounce    time.Duration // retained; no-op (writes commit before return)
	WallClock          bool          // stamp records with wall time, not the seed clock (see store.Options)
	// RefuseForwardMigration refuses to open a persist stamped below this
	// build's schema version instead of migrating it forward — for
	// embedders whose dev builds must not move a release-written persist
	// past the release that still reads it (gadak GDK-1967). NewEmbedded
	// fails with a *PersistForwardRefusedError before any write; the
	// file is left exactly as the older build wrote it.
	RefuseForwardMigration bool
}

// PersistForwardRefusedError is NewEmbedded's refusal to open a persist
// stamped below this build's schema version when
// EmbeddedConfig.RefuseForwardMigration is set (gadak GDK-1967): the file
// was left exactly as the older build wrote it — no migration, no backup,
// the stamp unchanged — and moving it forward is the embedder's call, not
// this build's. An alias of the store type, so errors.As works without
// importing anything under internal/.
type PersistForwardRefusedError = store.PersistForwardRefusedError

// PersistSchemaVersion is the persist schema stamp this build writes
// (PRAGMA user_version), so an embedder can print "persist <have> —
// build <want>" next to a PersistForwardRefusedError without knowing the
// constant.
func PersistSchemaVersion() int { return store.PersistSchemaVersion() }

// Embedded is issuetap as an in-process dependency: the public embedding
// contract (임베딩용 공개 계약). It serves the full HTTP surface — Jira
// Cloud v3 under /rest/api/3, Confluence under /wiki, the dashboard API
// under /api, and the embedded web UI — behind one http.Handler. No
// internal type appears in any signature, so this package is the only
// import an embedding program needs.
type Embedded struct {
	st *store.Store
	h  http.Handler
}

// NewEmbedded builds an in-process issuetap. Configuration errors (an
// unreadable fixture, a corrupt persistence file) are returned, never
// swallowed into an empty server.
func NewEmbedded(cfg EmbeddedConfig) (*Embedded, error) {
	seed := cfg.Seed
	if seed == 0 {
		seed = 1
	}
	loc := locale.Parse(cfg.Locale)
	ccfg := config.Config{
		Locale:  loc,
		Dialect: dialect.Config{Kind: dialect.Parse(cfg.Dialect), ContextPath: dialect.NormalizeContext(cfg.ContextPath)},
		Seed:    seed,
		Email:   cfg.Email,
		Token:   cfg.Token,

		MaxAttachmentBytes: cfg.MaxAttachmentBytes,
	}
	persistLoaded := false
	if cfg.PersistPath != "" {
		if _, err := os.Stat(cfg.PersistPath); err == nil {
			persistLoaded = true
		} else if !errors.Is(err, fs.ErrNotExist) {
			return nil, fmt.Errorf("persist %s: %w", cfg.PersistPath, err)
		}
	}
	st, err := store.Open(store.Options{
		Seed: seed, Locale: loc,
		PersistPath: cfg.PersistPath, PersistDebounce: cfg.PersistDebounce, BlobDir: cfg.BlobDir,
		WallClock:              cfg.WallClock,
		RefuseForwardMigration: cfg.RefuseForwardMigration,
	})
	if err != nil {
		return nil, err
	}
	if !persistLoaded {
		var doc fixtures.Doc
		seeded := false
		switch {
		case cfg.FixturePath != "":
			doc, err = fixtures.Load(cfg.FixturePath)
			seeded = true
		case len(cfg.FixtureBytes) > 0:
			doc, err = fixtures.Parse(cfg.FixtureBytes, "")
			seeded = true
		}
		if err != nil {
			return nil, err
		}
		if seeded {
			if err := st.Apply(doc); err != nil {
				return nil, err
			}
		}
	}
	if cfg.Locale != "" { // explicit locale beats the fixture's locale: field
		st.SetLocale(loc)
	}
	ui, uiOK := WebUI()
	srv := api.New(ccfg, st, nil, ui, uiOK)
	return &Embedded{st: st, h: srv.Handler()}, nil
}

// ServeHTTP serves the whole issuetap surface. Mount it on its own
// httptest server, mux, or listener.
func (e *Embedded) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	e.h.ServeHTTP(w, r)
}

// SetLocale changes the overlay locale of a live embedded store — the
// runtime half of the embedding contract for programs whose workspace
// language is a setting (gadak GDK-597): a config change must reach the
// already-opened store without dropping the persist lock. Data ids do not
// change; the store remains on whatever priority-locale role it was
// opened with. The locale is persisted like any other mutation.
func (e *Embedded) SetLocale(loc string) error {
	return e.st.SetLocale(locale.Parse(loc))
}

// LoadFixture replaces the graph with a YAML/JSON fixture file.
func (e *Embedded) LoadFixture(path string) error {
	doc, err := fixtures.Load(path)
	if err != nil {
		return err
	}
	return e.st.Apply(doc)
}

// LoadFixtureBytes replaces the graph with an in-memory YAML/JSON
// fixture document.
func (e *Embedded) LoadFixtureBytes(b []byte) error {
	doc, err := fixtures.Parse(b, "")
	if err != nil {
		return err
	}
	return e.st.Apply(doc)
}

// Snapshot returns the current graph as a YAML fixture document — the
// same bytes `issuetap fixtures snapshot` produces. Attachment content is
// included (inline text or base64) so the document round-trips.
func (e *Embedded) Snapshot() ([]byte, error) {
	return fixtures.MarshalYAML(e.st.Snapshot())
}

// Close checkpoints on-disk persistence (when armed). Always call
// before dropping the Embedded value.
func (e *Embedded) Close() error {
	return e.st.Close()
}
