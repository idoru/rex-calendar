package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	_ "time/tzdata"
	"unicode"
)

// Store one complete snapshot per revision. A single select returns a consistent
// set of destinations. A tombstone keeps deleted IDs from accidentally reviving.
const schema = `
CREATE TABLE IF NOT EXISTS revisions (
 calendar TEXT NOT NULL, id TEXT NOT NULL, revision INTEGER NOT NULL,
 changed_at TEXT NOT NULL, body TEXT, PRIMARY KEY(calendar,id,revision)
) WITHOUT ROWID;
CREATE VIEW IF NOT EXISTS current_events AS
 SELECT r.* FROM revisions r WHERE body IS NOT NULL AND NOT EXISTS (
 SELECT 1 FROM revisions n WHERE n.calendar=r.calendar AND n.id=r.id AND n.revision>r.revision
);`

type Target struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Note   string `json:"note,omitempty"`
}

type Action struct {
	Label    string `json:"label"`
	Workflow string `json:"workflow"`
}

type Event struct {
	ID          string                     `json:"id"`
	Revision    int                        `json:"revision,omitempty"`
	Title       string                     `json:"title"`
	At          time.Time                  `json:"at"`
	Status      string                     `json:"status"`
	Description string                     `json:"description,omitempty"`
	Source      string                     `json:"source,omitempty"`
	Targets     []Target                   `json:"targets,omitempty"`
	Actions     []Action                   `json:"actions,omitempty"`
	Metadata    map[string]json.RawMessage `json:"metadata,omitempty"`
}

func printable(s string) bool {
	return strings.TrimSpace(s) != "" && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) && r != '\u200d' }) < 0
}

func (e *Event) normalize() error {
	if !identifier.MatchString(e.ID) || !printable(e.Title) || e.At.IsZero() {
		return errors.New("event needs an ID, printable title and RFC3339 time")
	}
	e.At = e.At.UTC()
	if e.Status == "" {
		e.Status = "pending"
	}
	if !identifier.MatchString(e.Status) {
		return errors.New("invalid status")
	}
	seen := map[string]bool{}
	// Unknown states outrank completion and remain visible.
	rank := map[string]int{"posted": 1, "pending": 3, "posting": 4, "needs_attn": 5}
	best := 0
	for _, t := range e.Targets {
		if !printable(t.Name) || seen[t.Name] || !identifier.MatchString(t.Status) {
			return errors.New("each target needs a unique name and status")
		}
		seen[t.Name] = true
		n := rank[t.Status]
		if n == 0 {
			n = 2
		}
		if n > best {
			best = n
			e.Status = t.Status
		}
	}
	if len(e.Actions) > 9 {
		return errors.New("at most nine actions per event")
	}
	for _, a := range e.Actions {
		if !printable(a.Label) || !identifier.MatchString(a.Workflow) {
			return errors.New("invalid action label or workflow")
		}
	}
	return nil
}

type store struct {
	db       *sql.DB
	calendar string
}

func (s store) list(q interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}) ([]Event, error) {
	rows, err := q.QueryContext(context.Background(), "SELECT body FROM current_events WHERE calendar=? ORDER BY id", s.calendar)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		var b []byte
		var e Event
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &e); err != nil {
			return nil, err
		}
		events = append(events, e)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	slices.SortStableFunc(events, func(a, b Event) int { return a.At.Compare(b.At) })
	return events, nil
}

func (s store) get(id string) (Event, error) {
	var b []byte
	if err := s.db.QueryRowContext(context.Background(), "SELECT body FROM current_events WHERE calendar=? AND id=?", s.calendar, id).Scan(&b); err != nil {
		return Event{}, err
	}
	var e Event
	err := json.Unmarshal(b, &e)
	return e, err
}

type revision struct {
	Number  int             `json:"revision"`
	Changed string          `json:"changed_at"`
	Body    json.RawMessage `json:"event"`
}

func (s store) history(id string) ([]revision, error) {
	rows, err := s.db.QueryContext(context.Background(), "SELECT revision,changed_at,body FROM revisions WHERE calendar=? AND id=? ORDER BY revision", s.calendar, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []revision{}
	for rows.Next() {
		var r revision
		var b []byte
		if err = rows.Scan(&r.Number, &r.Changed, &b); err != nil {
			return nil, err
		}
		r.Body = b
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s store) save(e Event, remove bool) (Event, error) {
	if err := e.normalize(); err != nil {
		return Event{}, err
	}
	if e.Revision < 0 {
		return Event{}, errors.New("revision must be nonnegative")
	}
	previous := e.Revision
	e.Revision++
	var body any
	if !remove {
		b, err := json.Marshal(e)
		if err != nil {
			return Event{}, err
		}
		body = string(b)
	}
	// Compare and append in a single SQLite write, including for brand new IDs.
	result, err := s.db.ExecContext(context.Background(), `INSERT INTO revisions(calendar,id,revision,changed_at,body)
 SELECT ?,?,?,?,? WHERE COALESCE((SELECT MAX(revision) FROM revisions WHERE calendar=? AND id=?),0)=?
 AND NOT EXISTS (SELECT 1 FROM revisions WHERE calendar=? AND id=? AND body IS NULL)`,
		s.calendar, e.ID, e.Revision, time.Now().UTC().Format(time.RFC3339Nano), body, s.calendar, e.ID, previous, s.calendar, e.ID)
	if err != nil {
		return Event{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return Event{}, err
	}
	if n != 1 {
		// An identical publish retried after a lost acknowledgement is harmless.
		if !remove {
			latest, readErr := s.get(e.ID)
			if readErr == nil {
				e.Revision = latest.Revision
				a, _ := json.Marshal(e)
				b, _ := json.Marshal(latest)
				if string(a) == string(b) {
					return latest, nil
				}
			}
		}
		return Event{}, fmt.Errorf("revision conflict for %s (expected %d), fetch the latest event", e.ID, previous)
	}
	return e, nil
}
