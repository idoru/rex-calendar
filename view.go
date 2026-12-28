package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

type tick time.Time
type completion struct{ err error }

type model struct {
	store
	conn                         *sql.Conn
	version                      int
	day                          time.Time
	mode, filter, notice         string
	width, height, index, offset int
	all, events                  []Event
	detail, interactive          bool
}

func show(s store, day time.Time, mode string, interact bool) error {
	// PRAGMA data_version comparisons only make sense on the same connection.
	conn, err := s.db.Conn(context.Background())
	if err != nil {
		return err
	}
	defer conn.Close()
	m := &model{store: s, day: day, mode: mode, interactive: interact, conn: conn}
	if err = m.refresh(); err != nil {
		return err
	}
	_, err = tea.NewProgram(m).Run()
	return err
}

func (m *model) refresh() error {
	var v int
	if err := m.conn.QueryRowContext(context.Background(), "PRAGMA data_version").Scan(&v); err != nil {
		return err
	}
	if v == m.version && m.all != nil {
		return nil
	}
	events, err := m.list(m.conn)
	if err != nil {
		return err
	}
	m.version = v
	m.all = events
	m.selectEvents(m.current().ID)
	return nil
}

func dayStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, t.Location())
}

func sunday(t time.Time) time.Time { return dayStart(t).AddDate(0, 0, -int(t.Weekday())) }

func first(t time.Time) time.Time { return dayStart(t).AddDate(0, 0, 1-t.Day()) }

func (m *model) period() (time.Time, time.Time) {
	switch m.mode {
	case "month":
		start := first(m.day)
		return start, start.AddDate(0, 1, 0)
	case "week":
		start := sunday(m.day)
		return start, start.AddDate(0, 0, 7)
	default:
		start := dayStart(m.day)
		return start, start.AddDate(0, 0, 1)
	}
}

func (m *model) current() Event {
	if m.index >= len(m.events) {
		return Event{}
	}
	return m.events[m.index]
}

func (m *model) selectEvents(id string) {
	start, end := m.period()
	m.events = nil
	m.index = 0
	found := -1
	nearest := -1
	for _, e := range m.all {
		if e.At.Before(start) || !e.At.Before(end) || m.filter != "" && e.Status != m.filter {
			continue
		}
		e.At = e.At.In(m.day.Location())
		if e.ID == id {
			found = len(m.events)
		}
		if nearest < 0 && !e.At.Before(dayStart(m.day)) {
			nearest = len(m.events)
		}
		m.events = append(m.events, e)
	}
	if found >= 0 {
		m.index = found
		return
	}
	m.detail = false
	m.offset = 0
	if nearest >= 0 {
		m.index = nearest
	} else if len(m.events) > 0 {
		m.index = len(m.events) - 1
	}
}

func (m *model) move(step int) {
	switch m.mode {
	case "month":
		d := first(m.day).AddDate(0, step, 0)
		last := d.AddDate(0, 1, -1).Day()
		m.day = d.AddDate(0, 0, min(m.day.Day(), last)-1)
	case "week":
		m.day = m.day.AddDate(0, 0, 7*step)
	default:
		m.day = m.day.AddDate(0, 0, step)
	}
	m.selectEvents("")
}

func later() tea.Cmd { return tea.Tick(time.Second, func(t time.Time) tea.Msg { return tick(t) }) }

func (m *model) Init() tea.Cmd { return later() }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tick:
		if err := m.refresh(); err != nil {
			m.notice = "Read error · " + err.Error()
		} else if strings.HasPrefix(m.notice, "Read error") {
			m.notice = ""
		}
		return m, later()
	case tea.WindowSizeMsg:
		m.width = v.Width
		m.height = v.Height
	case tea.KeyPressMsg:
		return m, m.key(v.String())
	case tea.MouseClickMsg:
		if v.Button == tea.MouseLeft {
			return m, m.click(v.X, v.Y)
		}
	case tea.MouseWheelMsg:
		if v.Button == tea.MouseWheelUp {
			return m, m.key("up")
		}
		return m, m.key("down")
	case completion:
		if v.err != nil {
			m.notice = "Workflow error · " + v.err.Error()
		} else {
			m.notice = "Workflow closed · check rex-interact inbox for submissions"
		}
	}
	return m, nil
}

func (m *model) key(k string) tea.Cmd {
	m.notice = ""
	if k == "q" || k == "ctrl+c" {
		return tea.Quit
	}
	if m.detail {
		switch k {
		case "esc", "enter", "backspace":
			m.detail = false
			m.offset = 0
		case "up", "k":
			m.offset = max(0, m.offset-1)
		case "down", "j":
			m.offset++
		default:
			if len(k) == 1 && k[0] >= '1' && k[0] <= '9' {
				return m.runAction(int(k[0] - '1'))
			}
		}
		return nil
	}
	id := m.current().ID
	switch k {
	case "d", "w", "m", "tab":
		if k == "tab" {
			k = map[string]string{"day": "w", "week": "m", "month": "d"}[m.mode]
		}
		m.mode = map[string]string{"d": "day", "w": "week", "m": "month"}[k]
		m.selectEvents(id)
	case "left":
		m.move(-1)
	case "right":
		m.move(1)
	case "up", "k", "down", "j":
		step := 1
		if k == "up" || k == "k" {
			step = -1
		}
		if m.mode == "month" {
			m.day = m.day.AddDate(0, 0, step)
			m.selectEvents("")
		} else if n := len(m.events); n > 0 {
			m.index = (m.index + n + step) % n
			m.day = m.current().At
		}
	case "enter":
		if m.mode == "month" {
			return m.key("d")
		}
		m.detail = len(m.events) > 0
	case "t":
		m.day = time.Now().In(m.day.Location())
		m.selectEvents("")
	case "1", "2", "3", "4", "a", "esc":
		state := map[string]string{"1": "pending", "2": "posting", "3": "posted", "4": "needs_attn", "a": "needs_attn"}[k]
		if state == m.filter {
			state = ""
		}
		m.filter = state
		m.selectEvents(id)
	}
	return nil
}

func (m *model) runAction(i int) tea.Cmd {
	e := m.current()
	if !m.interactive || i >= len(e.Actions) {
		return nil
	}
	if err := m.refresh(); err != nil || e.ID != m.current().ID || e.Revision != m.current().Revision {
		m.notice = "Event changed · review the latest revision"
		return nil
	}
	data, err := json.Marshal(map[string]any{"calendar": m.calendar, "event_id": e.ID, "revision": e.Revision, "action": i + 1})
	if err != nil {
		m.notice = err.Error()
		return nil
	}
	app := os.Getenv("REX_INTERACT_BIN")
	if app == "" {
		app = "rex-interact"
	}
	cmd := exec.CommandContext(context.Background(), app, "run", e.Actions[i].Workflow, "--context", string(data), "--once")
	return tea.ExecProcess(cmd, func(err error) tea.Msg { return completion{err} })
}

const (
	purple = "#B8ACFF"
	soft   = "#A8B6D2"
	green  = "#69E2B5"
	gold   = "#FFBF69"
	blue   = "#86C9FF"
)

var states = []string{"pending", "posting", "posted", "needs_attn"}

func ink(c, t string) string { return lip.NewStyle().Foreground(lip.Color(c)).Render(t) }

func selected(t string) string {
	return lip.NewStyle().Bold(true).Foreground(lip.Color("#171934")).Background(lip.Color(purple)).Render(t)
}

func safe(t string) string {
	return strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) && r != '\u200d' {
			return ' '
		}
		return r
	}, t)
}

func badge(state string) string {
	switch state {
	case "pending":
		return ink(blue, "○ Pending")
	case "posting":
		return ink(purple, "◉ Posting")
	case "posted":
		return ink(green, "✓ Posted")
	case "needs_attn":
		return ink(gold, "! Needs attn")
	}
	return ink(soft, "• "+state)
}

func fit(s string, w int) string {
	if w <= 0 {
		return ""
	}
	s = ansi.Truncate(s, w, "…")
	return s + strings.Repeat(" ", max(0, w-lip.Width(s)))
}

func (m *model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
