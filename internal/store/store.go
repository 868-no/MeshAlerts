// Package store keeps the persistent state: what was fetched, which items are
// known, and what has been told to the mesh.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"time"

	_ "modernc.org/sqlite" // SQLite driver in pure Go

	"github.com/868-no/MeshAlerts/internal/fetch"
	"github.com/868-no/MeshAlerts/internal/item"
)

// Kind says what happened to an item.
type Kind string

// Event kinds.
const (
	New      Kind = "new"
	Changed  Kind = "changed"
	Resolved Kind = "resolved"
)

// Event is a change worth considering for publication.
type Event struct {
	Kind Kind
	Item item.Item
	// PrevSeverity is the severity before a change; equal to Item.Severity for new items.
	PrevSeverity item.Severity
}

// Store wraps the SQLite database.
type Store struct {
	db *sql.DB
}

const schema = `
CREATE TABLE IF NOT EXISTS fetch_state (
	url TEXT PRIMARY KEY,
	etag TEXT NOT NULL DEFAULT '',
	last_modified TEXT NOT NULL DEFAULT '',
	body_hash TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS source_state (
	source TEXT PRIMARY KEY,
	seeded INTEGER NOT NULL DEFAULT 0,
	last_success INTEGER NOT NULL DEFAULT 0,
	failures INTEGER NOT NULL DEFAULT 0
);
CREATE TABLE IF NOT EXISTS items (
	source TEXT NOT NULL,
	source_id TEXT NOT NULL,
	hash TEXT NOT NULL,
	category TEXT NOT NULL,
	severity INTEGER NOT NULL,
	area TEXT NOT NULL,
	title TEXT NOT NULL,
	text TEXT NOT NULL,
	starts INTEGER NOT NULL,
	ends INTEGER NOT NULL,
	active INTEGER NOT NULL,
	first_seen INTEGER NOT NULL,
	last_seen INTEGER NOT NULL,
	PRIMARY KEY (source, source_id)
);
CREATE TABLE IF NOT EXISTS ai_cache (
	key TEXT PRIMARY KEY,
	text TEXT NOT NULL,
	created INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS published (
	source TEXT NOT NULL,
	source_id TEXT NOT NULL,
	severity INTEGER NOT NULL,
	published_at INTEGER NOT NULL,
	text TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (source, source_id)
);
`

// migrate brings a database made by an earlier version up to the schema.
func migrate(ctx context.Context, db *sql.DB) error {
	var n int
	err := db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM pragma_table_info('published') WHERE name = 'text'`).Scan(&n)
	if err != nil || n > 0 {
		return err
	}
	// Older records did not keep the text that was told. The item's current
	// text is the best stand-in: it stops a repeat of what is already known.
	_, err = db.ExecContext(ctx, `
		ALTER TABLE published ADD COLUMN text TEXT NOT NULL DEFAULT '';
		UPDATE published SET text = COALESCE((SELECT i.text FROM items i
			WHERE i.source = published.source AND i.source_id = published.source_id), '')`)
	return err
}

// Open opens (and if needed creates) the database at path.
func Open(ctx context.Context, path string) (*Store, error) {
	q := url.Values{}
	q.Add("_pragma", "busy_timeout(5000)")
	q.Add("_pragma", "journal_mode(WAL)")
	q.Add("_pragma", "foreign_keys(1)")
	db, err := sql.Open("sqlite", "file:"+path+"?"+q.Encode())
	if err != nil {
		return nil, err
	}
	// One connection keeps writes serialised and makes ":memory:" behave.
	db.SetMaxOpenConns(1)
	if _, err := db.ExecContext(ctx, schema); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("create schema: %w", err)
	}
	if err := migrate(ctx, db); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("migrate schema: %w", err)
	}
	return &Store{db: db}, nil
}

// Close closes the database.
func (s *Store) Close() error { return s.db.Close() }

// FetchState implements fetch.StateStore.
func (s *Store) FetchState(ctx context.Context, u string) (fetch.State, error) {
	var st fetch.State
	err := s.db.QueryRowContext(ctx,
		`SELECT etag, last_modified, body_hash FROM fetch_state WHERE url = ?`, u).
		Scan(&st.ETag, &st.LastModified, &st.BodyHash)
	if errors.Is(err, sql.ErrNoRows) {
		return fetch.State{}, nil
	}
	return st, err
}

// SaveFetchState implements fetch.StateStore.
func (s *Store) SaveFetchState(ctx context.Context, u string, st fetch.State) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO fetch_state (url, etag, last_modified, body_hash) VALUES (?, ?, ?, ?)
		ON CONFLICT (url) DO UPDATE SET etag = excluded.etag,
			last_modified = excluded.last_modified, body_hash = excluded.body_hash`,
		u, st.ETag, st.LastModified, st.BodyHash)
	return err
}

// SourceState is the bookkeeping for one source.
type SourceState struct {
	Seeded      bool
	LastSuccess time.Time
	Failures    int
}

// Source returns the bookkeeping for a source.
func (s *Store) Source(ctx context.Context, name string) (SourceState, error) {
	var st SourceState
	var last int64
	err := s.db.QueryRowContext(ctx,
		`SELECT seeded, last_success, failures FROM source_state WHERE source = ?`, name).
		Scan(&st.Seeded, &last, &st.Failures)
	if errors.Is(err, sql.ErrNoRows) {
		return SourceState{}, nil
	}
	st.LastSuccess = fromUnix(last)
	return st, err
}

// RecordSuccess notes a successful fetch cycle and clears the failure count.
func (s *Store) RecordSuccess(ctx context.Context, name string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO source_state (source, last_success, failures) VALUES (?, ?, 0)
		ON CONFLICT (source) DO UPDATE SET last_success = excluded.last_success, failures = 0`,
		name, now.Unix())
	return err
}

// RecordFailure increments the failure count and returns the new value.
func (s *Store) RecordFailure(ctx context.Context, name string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `
		INSERT INTO source_state (source, failures) VALUES (?, 1)
		ON CONFLICT (source) DO UPDATE SET failures = failures + 1
		RETURNING failures`, name).Scan(&n)
	return n, err
}

// LastSuccess returns the most recent successful fetch across all sources.
func (s *Store) LastSuccess(ctx context.Context) (time.Time, error) {
	var last sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT MAX(last_success) FROM source_state`).Scan(&last)
	return fromUnix(last.Int64), err
}

// ActiveCount returns how many active items a source currently has.
func (s *Store) ActiveCount(ctx context.Context, source string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*) FROM items WHERE source = ? AND active = 1`, source).Scan(&n)
	return n, err
}

type known struct {
	hash     string
	severity item.Severity
	active   bool
}

// Apply compares freshly fetched items with what is stored and returns the
// resulting events.
//
// When snapshot is true the items are the complete set of what is currently
// ongoing at the source, so a stored active item that is missing has ended.
// The first Apply for a source seeds the store and returns no events.
func (s *Store) Apply(ctx context.Context, source string, items []item.Item, snapshot bool, now time.Time) ([]Event, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()

	var seeded bool
	err = tx.QueryRowContext(ctx, `SELECT seeded FROM source_state WHERE source = ?`, source).Scan(&seeded)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	prev, err := loadKnown(ctx, tx, source)
	if err != nil {
		return nil, err
	}

	var events []Event
	seen := make(map[string]bool, len(items))
	for _, it := range items {
		if it.Source != source {
			return nil, fmt.Errorf("item %q belongs to source %q, not %q", it.SourceID, it.Source, source)
		}
		if seen[it.SourceID] {
			continue // a source listing the same incident twice
		}
		seen[it.SourceID] = true

		hash := it.Hash()
		old, exists := prev[it.SourceID]
		switch {
		case !exists || (!old.active && it.Active):
			if it.Active {
				events = append(events, Event{Kind: New, Item: it, PrevSeverity: it.Severity})
			}
		case old.active && !it.Active:
			if !it.Momentary {
				events = append(events, Event{Kind: Resolved, Item: it, PrevSeverity: old.severity})
			}
		case old.active && old.hash != hash:
			events = append(events, Event{Kind: Changed, Item: it, PrevSeverity: old.severity})
		}
		if err := upsert(ctx, tx, it, hash, now); err != nil {
			return nil, err
		}
	}

	if snapshot {
		gone, err := endMissing(ctx, tx, source, seen, now)
		if err != nil {
			return nil, err
		}
		events = append(events, gone...)
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO source_state (source, seeded) VALUES (?, 1)
		ON CONFLICT (source) DO UPDATE SET seeded = 1`, source); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	if !seeded {
		return nil, nil
	}
	return events, nil
}

func loadKnown(ctx context.Context, tx *sql.Tx, source string) (map[string]known, error) {
	rows, err := tx.QueryContext(ctx,
		`SELECT source_id, hash, severity, active FROM items WHERE source = ?`, source)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := map[string]known{}
	for rows.Next() {
		var id string
		var k known
		if err := rows.Scan(&id, &k.hash, &k.severity, &k.active); err != nil {
			return nil, err
		}
		out[id] = k
	}
	return out, rows.Err()
}

func upsert(ctx context.Context, tx *sql.Tx, it item.Item, hash string, now time.Time) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO items (source, source_id, hash, category, severity, area, title, text,
			starts, ends, active, first_seen, last_seen)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (source, source_id) DO UPDATE SET hash = excluded.hash,
			category = excluded.category, severity = excluded.severity, area = excluded.area,
			title = excluded.title, text = excluded.text, starts = excluded.starts,
			ends = excluded.ends, active = excluded.active, last_seen = excluded.last_seen`,
		it.Source, it.SourceID, hash, it.Category, int(it.Severity), it.Area, it.Title, it.Text,
		toUnix(it.Starts), toUnix(it.Ends), it.Active, now.Unix(), now.Unix())
	return err
}

// endMissing marks active items that are absent from a snapshot as ended.
func endMissing(ctx context.Context, tx *sql.Tx, source string, seen map[string]bool, now time.Time) ([]Event, error) {
	gone, err := activeMissing(ctx, tx, source, seen)
	if err != nil {
		return nil, err
	}
	for _, e := range gone {
		if _, err := tx.ExecContext(ctx, `
			UPDATE items SET active = 0, hash = ?, last_seen = ? WHERE source = ? AND source_id = ?`,
			e.Item.Hash(), now.Unix(), source, e.Item.SourceID); err != nil {
			return nil, err
		}
	}
	return gone, nil
}

// activeMissing lists stored active items that are not in seen. The rows are
// read fully before returning, so the caller can write on the same connection.
func activeMissing(ctx context.Context, tx *sql.Tx, source string, seen map[string]bool) ([]Event, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT source_id, category, severity, area, title, text, starts, ends
		FROM items WHERE source = ? AND active = 1`, source)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var gone []Event
	for rows.Next() {
		it := item.Item{Source: source}
		var starts, ends int64
		if err := rows.Scan(&it.SourceID, &it.Category, &it.Severity, &it.Area, &it.Title,
			&it.Text, &starts, &ends); err != nil {
			return nil, err
		}
		if seen[it.SourceID] {
			continue
		}
		it.Starts, it.Ends = fromUnix(starts), fromUnix(ends)
		gone = append(gone, Event{Kind: Resolved, Item: it, PrevSeverity: it.Severity})
	}
	return gone, rows.Err()
}

// Publication is the record of what was told to the mesh about an item.
type Publication struct {
	Severity    item.Severity
	PublishedAt time.Time
	Text        string // the item's own text when it was told
}

// Published returns the publish record for an item, if any.
func (s *Store) Published(ctx context.Context, source, id string) (Publication, bool, error) {
	var p Publication
	var at int64
	err := s.db.QueryRowContext(ctx,
		`SELECT severity, published_at, text FROM published WHERE source = ? AND source_id = ?`,
		source, id).Scan(&p.Severity, &at, &p.Text)
	if errors.Is(err, sql.ErrNoRows) {
		return Publication{}, false, nil
	}
	p.PublishedAt = fromUnix(at)
	return p, err == nil, err
}

// MarkPublished records that an item was sent at the given severity, and the
// text it had then, so that later news about it can be told from a repeat.
func (s *Store) MarkPublished(ctx context.Context, source, id string, sev item.Severity, text string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO published (source, source_id, severity, published_at, text) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (source, source_id) DO UPDATE SET severity = excluded.severity,
			published_at = excluded.published_at, text = excluded.text`, source, id, int(sev), now.Unix(), text)
	return err
}

// ClearPublished forgets the publish record of an item, so that a recurrence
// is announced again.
func (s *Store) ClearPublished(ctx context.Context, source, id string) error {
	_, err := s.db.ExecContext(ctx,
		`DELETE FROM published WHERE source = ? AND source_id = ?`, source, id)
	return err
}

// AICached returns a previously accepted model rewrite.
func (s *Store) AICached(ctx context.Context, key string) (string, bool, error) {
	var text string
	err := s.db.QueryRowContext(ctx, `SELECT text FROM ai_cache WHERE key = ?`, key).Scan(&text)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	return text, err == nil, err
}

// SaveAI stores an accepted model rewrite.
func (s *Store) SaveAI(ctx context.Context, key, text string, now time.Time) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO ai_cache (key, text, created) VALUES (?, ?, ?)
		ON CONFLICT (key) DO UPDATE SET text = excluded.text, created = excluded.created`,
		key, text, now.Unix())
	return err
}

// Prune removes ended items last seen before itemCutoff and publish records
// older than publishedCutoff. The publish record is kept longer so a
// long-running item is not announced twice.
func (s *Store) Prune(ctx context.Context, itemCutoff, publishedCutoff time.Time) error {
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM items WHERE active = 0 AND last_seen < ?`, itemCutoff.Unix()); err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx,
		`DELETE FROM ai_cache WHERE created < ?`, itemCutoff.Unix()); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `
		DELETE FROM published WHERE published_at < ? AND NOT EXISTS (
			SELECT 1 FROM items i WHERE i.source = published.source
				AND i.source_id = published.source_id AND i.active = 1)`,
		publishedCutoff.Unix())
	return err
}

func toUnix(t time.Time) int64 {
	if t.IsZero() {
		return 0
	}
	return t.Unix()
}

func fromUnix(v int64) time.Time {
	if v == 0 {
		return time.Time{}
	}
	return time.Unix(v, 0).UTC()
}
