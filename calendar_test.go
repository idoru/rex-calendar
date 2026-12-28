package main

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

func testStore(t *testing.T, path, calendar string) store {
	t.Helper()
	db, err := openDB(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	return store{db, calendar}
}

func sample() Event {
	return Event{ID: "clip", Title: "Night Drive", At: time.Date(2026, 12, 27, 17, 0, 0, 0, time.UTC), Targets: []Target{{Name: "X", Status: "posted"}, {Name: "TikTok", Status: "needs_attn", Note: "Add sound"}}}
}

func TestPublishAndReconcile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "db ?#.sqlite")
	a := testStore(t, path, "social")
	b := testStore(t, path, "social")
	e, err := a.save(sample(), false)
	if err != nil || e.Revision != 1 || e.Status != "needs_attn" {
		t.Fatal(e, err)
	}
	retry, err := b.save(sample(), false)
	if err != nil || retry.Revision != 1 {
		t.Fatal(retry, err)
	}
	stale, err := b.get(e.ID)
	if err != nil {
		t.Fatal(err)
	}
	e.Targets[1].Status = "posted"
	updated, err := a.save(e, false)
	if err != nil || updated.Status != "posted" {
		t.Fatal(updated, err)
	}
	stale.Title = "Conflicting edit"
	if _, err = b.save(stale, false); err == nil {
		t.Fatal("accepted stale edit")
	}
	other := testStore(t, path, "private")
	if _, err = other.get(e.ID); err == nil {
		t.Fatal("calendar isolation failed")
	}
	if _, err = b.save(updated, true); err != nil {
		t.Fatal(err)
	}
	if _, err = a.get(e.ID); err == nil {
		t.Fatal("deleted event is visible")
	}
	if _, err = a.save(sample(), false); err == nil {
		t.Fatal("retry revived a deletion")
	}
	versions, err := a.history(e.ID)
	if err != nil || len(versions) != 3 || versions[2].Body != nil {
		t.Fatal(versions, err)
	}
}

func TestViewFromAnotherWriter(t *testing.T) {
	path := filepath.Join(t.TempDir(), "events.db")
	reader := testStore(t, path, "social")
	writer := testStore(t, path, "social")
	loc, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	conn, err := reader.db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	m := model{store: reader, conn: conn, mode: "week", day: sample().At.In(loc), width: 103, height: 42}
	if err = m.refresh(); err != nil {
		t.Fatal(err)
	}
	e, err := writer.save(sample(), false)
	if err != nil {
		t.Fatal(err)
	}
	if err = m.refresh(); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"w", "d", "m"} {
		m.key(key)
		screen := ansi.Strip(m.View().Content)
		if !strings.Contains(screen, "Night Drive") || key != "m" && !strings.Contains(screen, "12:00 PM") {
			t.Fatal(screen)
		}
	}
	m.key("enter")
	m.key("enter")
	if !strings.Contains(m.render(), "Add sound") {
		t.Fatal("missing manual step")
	}
	if _, err = writer.save(e, true); err != nil {
		t.Fatal(err)
	}
	if err = m.refresh(); err != nil || m.detail || len(m.events) > 0 {
		t.Fatal("did not remove stale detail", err)
	}
	m.day = time.Date(2026, 3, 8, 12, 0, 0, 0, loc)
	start, end := m.period()
	if end.Sub(start) != 23*time.Hour {
		t.Fatal("lost DST boundary")
	}
}

func TestCLIWorkflow(t *testing.T) {
	t.Setenv("REX_CALENDAR_DB", filepath.Join(t.TempDir(), "db"))
	run := func(input string, args ...string) Event {
		t.Helper()
		var out bytes.Buffer
		cmd := command()
		cmd.SetOut(&out)
		cmd.SetIn(strings.NewReader(input))
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatal(err)
		}
		var e Event
		if err := json.Unmarshal(out.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		return e
	}
	e := run(`{"id":"draft","title":"Premiere","at":"2026-07-01T12:00:00-04:00","actions":[{"label":"Review","workflow":"approve"}],"targets":[{"name":"X","status":"posting"}]}`, "put")
	if e.At.Hour() != 16 {
		t.Fatal(e)
	}
	updated := run("", "update", "draft", "--revision", "1", "--target", "X", "--status", "posted")
	if updated.Revision != 2 || updated.Status != "posted" || updated.Actions[0].Workflow != "approve" {
		t.Fatal(updated)
	}
}
