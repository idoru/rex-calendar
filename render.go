package main

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	lip "charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

func (m *model) render() string {
	if m.width < 40 || m.height < 15 {
		return "Enlarge to 40 × 15"
	}
	w := m.width - 2
	lines := make([]string, m.height)
	tabs := ""
	for _, mode := range []string{"day", "week", "month"} {
		label := fmt.Sprintf(" %-5s ", mode)
		if mode == m.mode {
			tabs += selected(label)
		} else {
			tabs += ink(soft, label)
		}
	}
	lines[0] = fit(ink(purple, "▦  ")+m.calendar, w-21) + tabs
	start, end := m.period()
	caption := start.Format("Monday, Jan 2, 2006")
	if m.mode == "week" {
		caption = start.Format("Jan 2") + " – " + end.AddDate(0, 0, -1).Format("Jan 2, 2006")
	}
	if m.mode == "month" {
		caption = start.Format("January 2006")
	}
	zone := m.day.Location().String()
	if zone == "Local" || w < 58 {
		zone = m.day.Format("MST")
	}
	lines[2] = fit(caption, w-15-lip.Width(zone)) + ink(soft, zone) + ink(purple, "   ‹  Today  ›")
	var summary string
	for i, state := range states {
		n := 0
		for _, e := range m.all {
			if !e.At.Before(start) && e.At.Before(end) && e.Status == state {
				n++
			}
		}
		text := fmt.Sprintf("%s %d", badge(state), n)
		if w < 62 {
			text = fmt.Sprintf("%s %d", []string{"Pend", "Live", "Done", "Attn"}[i], n)
		}
		if m.filter == state {
			text = selected(ansi.Strip(text))
		}
		summary += text + "   "
	}
	lines[4] = summary
	body := lines[6 : len(lines)-2]
	footer := "D W M view   ← → period   ↑ ↓ select   Enter details   T today   1–4 filter   Esc clear   Q quit"
	switch {
	case m.detail:
		m.details(body, w)
		footer = "Esc back   ↑ ↓ scroll   Q quit"
		if m.interactive {
			footer += "   1–9 workflow"
		}
	case m.mode == "month":
		m.month(body, w)
	default:
		if len(body) >= 16 {
			m.strip(body, w)
			body = body[3:]
		}
		m.agenda(body, w)
	}
	if m.notice != "" {
		lines[len(lines)-2] = ink(gold, safe(m.notice))
	}
	lines[len(lines)-1] = ink(soft, footer)
	for i, line := range lines {
		lines[i] = " " + ansi.Truncate(line, w, "…")
	}
	return strings.Join(lines, "\n")
}

func (m *model) strip(lines []string, w int) {
	start := sunday(m.day)
	end := start.AddDate(0, 0, 7)
	var dots [7]string
	width := w / 7
	for _, e := range m.all {
		if e.At.Before(start) || !e.At.Before(end) || m.filter != "" && m.filter != e.Status {
			continue
		}
		i := e.At.In(m.day.Location()).Weekday()
		if lip.Width(dots[i]) < width-1 {
			dots[i] += ansi.Truncate(badge(e.Status), 1, "")
		}
	}
	for i, dot := range dots {
		d := start.AddDate(0, 0, i)
		label := d.Format("Mon 2")
		if width < 7 {
			label = d.Format("02")
		}
		label = fit(label, width-1)
		if d.Equal(dayStart(m.day)) {
			label = selected(label)
		} else {
			label = ink(soft, label)
		}
		lines[0] += label + " "
		lines[1] += fit(dot, width)
	}
}

func (m *model) agendaLayout(h, w int) (int, int, int) {
	if h >= 11 {
		h -= 4
	}
	stride := 1
	if m.mode == "day" || w < 70 || len(m.events)*2 <= h {
		stride = 2
	}
	if m.mode == "day" && len(m.events)*4 <= h {
		stride = 4
	}
	size := max(1, h/stride)
	start := max(0, min(m.index-size/2, len(m.events)-size))
	return stride, start, size
}

func targets(e Event) string {
	var names []string
	for _, t := range e.Targets {
		names = append(names, t.Name)
	}
	return strings.Join(names, " · ")
}

func (m *model) agenda(lines []string, w int) {
	if len(m.events) == 0 {
		lines[0] = ink(soft, "No events in this period")
		if m.filter != "" {
			lines[0] = "No matches · Esc clears filter"
		}
		return
	}
	stride, start, count := m.agendaLayout(len(lines), w)
	last := ""
	for i := start; i < min(start+count, len(m.events)); i++ {
		e := m.events[i]
		n := (i - start) * stride
		date := ""
		if m.mode == "week" {
			stamp := e.At.Format("Mon 02")
			date = "        "
			if stamp != last {
				date = ink(purple, stamp) + "  "
				last = stamp
			}
		}
		clock := fmt.Sprintf(" %8s ", e.At.Format("3:04 PM"))
		mark := ink(soft, "│")
		if i == m.index {
			mark = ink(purple, "┃")
			clock = selected(clock)
		}
		prefix := date + mark + clock + " "
		width := w - lip.Width(prefix) - 14
		title := e.Title
		if stride == 1 && width > 32 {
			title = fit(title, width-19) + ink(soft, fit(targets(e), 19))
		}
		lines[n] = prefix + fit(title, width) + "  " + badge(e.Status)
		if stride >= 2 {
			var info []string
			for _, t := range e.Targets {
				info = append(info, t.Name+" "+badge(t.Status))
			}
			text := strings.Join(info, "   ")
			if text == "" {
				text = ink(soft, safe(e.Description))
			}
			lines[n+1] = strings.Repeat(" ", lip.Width(prefix)) + text
		}
		if stride == 4 {
			lines[n+2] = strings.Repeat(" ", lip.Width(prefix)) + ink(gold, note(e))
		}
	}
	if len(lines) >= 11 {
		e := m.current()
		panel := lines[len(lines)-4:]
		panel[0] = ink(soft, strings.Repeat("─", w))
		panel[1] = fmt.Sprintf("%d/%d   %s   %s", m.index+1, len(m.events), e.At.Format("Mon 2 · 3:04 PM MST"), e.Title)
		panel[2] = ink(soft, targets(e))
		if len(e.Actions) > 0 && m.interactive {
			panel[2] += ink(purple, "   ↵ Actions")
		}
		panel[3] = ink(gold, note(e))
	}
}

func note(e Event) string {
	for _, t := range e.Targets {
		if t.Note != "" && t.Status == e.Status {
			return safe(t.Note)
		}
	}
	return safe(e.Description)
}

func (m *model) month(lines []string, w int) {
	start := sunday(first(m.day))
	cw := w / 7
	rh := max(1, (len(lines)-1)/6)
	for _, name := range []string{"Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"} {
		lines[0] += ink(soft, fit(name, cw))
	}
	groups := map[int][]Event{}
	for _, e := range m.events {
		groups[e.At.Day()] = append(groups[e.At.Day()], e)
	}
	for i := range 42 {
		d := start.AddDate(0, 0, i)
		row := 1 + i/7*rh
		for j := range rh {
			if row+j >= len(lines) {
				break
			}
			cell := ""
			if d.Month() == m.day.Month() {
				events := groups[d.Day()]
				switch {
				case j == 0:
					cell = fmt.Sprintf("%2d", d.Day())
					if d.Day() == m.day.Day() {
						cell = selected(cell)
					} else if d.Equal(dayStart(time.Now().In(d.Location()))) {
						cell = ink(purple, cell)
					}
					if rh == 1 && len(events) > 0 {
						cell += " " + ansi.Truncate(badge(events[0].Status), 1, "")
					}
				case rh == 2 && len(events) > 1:
					for _, e := range events[:min(cw-1, len(events))] {
						cell += ansi.Truncate(badge(e.Status), 1, "")
					}
				case j == rh-1 && len(events) > j:
					cell = fmt.Sprintf("+%d more", len(events)-j+1)
				case j <= len(events):
					e := events[j-1]
					cell = ansi.Truncate(badge(e.Status), 1, "") + " " + e.Title
				}
			}
			lines[row+j] += fit(cell, cw-1) + " "
		}
	}
}

func (m *model) detailLines(w int) []string {
	e := m.current()
	rows := []string{ink(purple, e.At.Format("Mon, Jan 2 · 3:04 PM MST")) + "   " + badge(e.Status)}
	add := func(text string) { rows = append(rows, strings.Split(ansi.Hardwrap(safe(text), w, true), "\n")...) }
	add(e.Title)
	add(e.Description)
	for _, t := range e.Targets {
		add(t.Name + "   " + ansi.Strip(badge(t.Status)))
		if t.Note != "" {
			add("  " + t.Note)
		}
	}
	rows = append(rows, "", ink(soft, fmt.Sprintf("%s   r%d   %s", e.ID, e.Revision, safe(e.Source))))
	if len(e.Actions) > 0 && !m.interactive {
		rows = append(rows, ink(soft, "Open with --interact to enable actions"))
	}
	return rows
}

func (m *model) details(lines []string, w int) {
	rows := m.detailLines(w)
	if m.interactive {
		for i, a := range m.current().Actions {
			rows = append(rows, selected(fmt.Sprintf(" %d  %s ", i+1, a.Label))+"  "+ink(soft, a.Workflow))
		}
	}
	m.offset = min(m.offset, max(0, len(rows)-len(lines)))
	copy(lines, rows[m.offset:])
}

func (m *model) click(x, y int) tea.Cmd {
	if m.width < 40 || m.height < 15 {
		return nil
	}
	w := m.width - 2
	h := m.height - 8
	x--
	if m.detail {
		if y < 6 {
			return m.key("esc")
		}
		i := y - 6 + m.offset - len(m.detailLines(w))
		if i >= 0 && y < 6+h {
			return m.runAction(i)
		}
		return nil
	}
	if y == 0 && x >= w-21 && x < w {
		return m.key([]string{"d", "w", "m"}[(x-w+21)/7])
	}
	if y == 2 && x >= w-14 {
		if x < w-9 {
			return m.key("left")
		}
		if x >= w-3 {
			return m.key("right")
		}
		return m.key("t")
	}
	if y < 6 || y >= 6+h || x < 0 {
		return nil
	}
	if m.mode == "month" {
		row := (y - 7) / max(1, (h-1)/6)
		column := x / (w / 7)
		if y > 6 && row < 6 && column < 7 {
			m.day = sunday(first(m.day)).AddDate(0, 0, row*7+column)
			return m.key("d")
		}
		return nil
	}
	if h >= 16 {
		if y < 8 && x/(w/7) < 7 {
			m.day = sunday(m.day).AddDate(0, 0, x/(w/7))
			return m.key("d")
		}
		if y < 9 {
			return nil
		}
		y -= 3
		h -= 3
	}
	stride, start, count := m.agendaLayout(h, w)
	i := start + (y-6)/stride
	if i < start+count && i < len(m.events) {
		m.index = i
		m.day = m.current().At
		return m.key("enter")
	}
	return nil
}
