// Command rex-calendar shows agent-published events in a terminal.
package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"
)

var version = "dev"

func main() {
	if err := command().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

type handler func(store, []string) (any, error)

func command() *cobra.Command {
	var name string
	root := &cobra.Command{Use: "rex-calendar", Short: "Publish events and view a read-only calendar", Version: version, SilenceUsage: true, SilenceErrors: true}
	root.PersistentFlags().StringVar(&name, "calendar", "default", "named calendar")
	root.CompletionOptions.DisableDefaultCmd = true
	add := func(use, short string, argc int, fn handler) *cobra.Command {
		cmd := &cobra.Command{Use: use, Short: short, Args: cobra.ExactArgs(argc), RunE: func(cmd *cobra.Command, args []string) error {
			if !identifier.MatchString(name) {
				return errors.New("invalid calendar name")
			}
			path, err := dbPath()
			if err != nil {
				return err
			}
			db, err := openDB(path)
			if err != nil {
				return err
			}
			defer db.Close()
			result, err := fn(store{db, name}, args)
			if err != nil || result == nil {
				return err
			}
			return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
		}}
		root.AddCommand(cmd)
		return cmd
	}
	add("list", "List events in time order", 0, func(s store, _ []string) (any, error) { return s.list(s.db) })
	add("get ID", "Read the current revision", 1, func(s store, a []string) (any, error) { return s.get(a[0]) })
	add("history ID", "Read every revision including deletions", 1, func(s store, a []string) (any, error) { return s.history(a[0]) })
	add("put", "Write a complete event from stdin (JSON with ID and optional revision)", 0, func(s store, _ []string) (any, error) {
		var e Event
		if err := readJSON(root.InOrStdin(), &e); err != nil {
			return nil, err
		}
		return s.save(e, false)
	})
	var id, title, at, state, desc string
	var targets []string
	create := add("add", "Schedule a new event", 0, func(s store, _ []string) (any, error) {
		when, err := time.Parse(time.RFC3339, at)
		if err != nil {
			return nil, err
		}
		if id == "" {
			id = rand.Text()
		}
		e := Event{ID: id, At: when, Title: title, Status: state, Description: desc}
		for _, name := range targets {
			e.Targets = append(e.Targets, Target{Name: strings.TrimSpace(name), Status: state})
		}
		return s.save(e, false)
	})
	create.Flags().StringVar(&id, "id", "", "stable external ID (generated if omitted)")
	create.Flags().StringVar(&title, "title", "", "event title")
	create.Flags().StringVar(&desc, "description", "", "event description")
	create.Flags().StringVar(&at, "at", "", "RFC3339 instant, including offset")
	create.Flags().StringVar(&state, "status", "pending", "initial status")
	create.Flags().StringSliceVar(&targets, "targets", nil, "comma-separated destinations")
	var target, status, note, reschedule string
	var expected int
	update := add("update ID", "Change status, note or time using optimistic concurrency", 1, func(s store, a []string) (any, error) {
		e, err := s.get(a[0])
		if err != nil {
			return nil, err
		}
		if expected != 0 && e.Revision != expected {
			return nil, errors.New("stale revision")
		}
		if status == "" && note == "" && reschedule == "" {
			return nil, errors.New("supply --status, --note or --at")
		}
		if reschedule != "" {
			e.At, err = time.Parse(time.RFC3339, reschedule)
			if err != nil {
				return nil, err
			}
		}
		if target == "" {
			if status != "" {
				if len(e.Targets) > 0 {
					return nil, errors.New("choose a destination using --target")
				}
				e.Status = status
			}
			if note != "" {
				e.Description = note
			}
		} else {
			found := false
			for i, t := range e.Targets {
				if t.Name == target {
					found = true
					if status != "" {
						e.Targets[i].Status = status
						e.Targets[i].Note = note
					} else if note != "" {
						e.Targets[i].Note = note
					}
				}
			}
			if !found {
				return nil, errors.New("unknown target")
			}
		}
		return s.save(e, false)
	})
	update.Flags().StringVar(&target, "target", "", "destination to change")
	update.Flags().StringVar(&status, "status", "", "new event or target status")
	update.Flags().StringVar(&note, "note", "", "destination note or event description")
	update.Flags().StringVar(&reschedule, "at", "", "reschedule (RFC3339)")
	update.Flags().IntVar(&expected, "revision", 0, "require current revision")
	del := add("delete ID", "Remove an event while retaining history (requires --revision)", 1, func(s store, a []string) (any, error) {
		e, err := s.get(a[0])
		if err != nil {
			return nil, err
		}
		if e.Revision != expected {
			return nil, errors.New("pass current --revision to delete")
		}
		gone, err := s.save(e, true)
		return map[string]any{"deleted": gone.ID, "revision": gone.Revision}, err
	})
	del.Flags().IntVar(&expected, "revision", 0, "current revision")
	var mode, zone, date, session, block string
	var interact bool
	for _, use := range []string{"view", "open"} {
		cmd := add(use, map[string]string{"view": "View in this terminal", "open": "Open a Rex split (requires explicit session and block)"}[use], 0, func(s store, _ []string) (any, error) {
			loc, err := time.LoadLocation(zone)
			if err != nil {
				return nil, err
			}
			day := time.Now().In(loc)
			if date != "" {
				day, err = time.ParseInLocation(time.DateOnly, date, loc)
				if err != nil {
					return nil, err
				}
			}
			if mode != "day" && mode != "week" && mode != "month" {
				return nil, errors.New("view must be day, week or month")
			}
			if use == "view" {
				return nil, show(s, day, mode, interact)
			}
			if session == "" || block == "" {
				return nil, errors.New("specify --session and --block from rex block ls -A --short=false")
			}
			return openPane(session, block, s.calendar, mode, zone, day, interact)
		})
		cmd.Flags().StringVar(&mode, "view", "week", "day, week or month")
		cmd.Flags().StringVar(&zone, "zone", "Local", "IANA display time zone")
		cmd.Flags().StringVar(&date, "date", "", "selected date (YYYY-MM-DD)")
		cmd.Flags().BoolVar(&interact, "interact", false, "allow workflow buttons via rex-interact on PATH")
		if use == "open" {
			cmd.Flags().StringVarP(&session, "session", "s", "", "Rex session ID")
			cmd.Flags().StringVarP(&block, "block", "b", "", "Rex anchor block ID")
		}
	}
	return root
}

func openPane(session, block, calendar, mode, zone string, day time.Time, interact bool) (any, error) {
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	path, err := dbPath()
	if err != nil {
		return nil, err
	}
	args := []string{exe, "view", "--calendar", calendar, "--view", mode, "--zone", zone, "--date", day.Format(time.DateOnly)}
	if interact {
		args = append(args, "--interact")
	}
	env := map[string]string{"REX_CALENDAR_DB": path}
	if interact {
		var app string
		app, err = exec.LookPath("rex-interact")
		if err != nil {
			return nil, err
		}
		env["REX_INTERACT_BIN"] = app
		if p := os.Getenv("REX_INTERACT_DB"); p != "" {
			var absolute string
			absolute, err = filepath.Abs(p)
			if err != nil {
				return nil, err
			}
			env["REX_INTERACT_DB"] = absolute
		}
	}
	data, err := json.Marshal(map[string]any{"command": args, "env": env, "label": "Calendar · " + calendar})
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(context.Background(), "rex", "do", "-s", session, "-b", block, "--json", "--args", string(data), "-")
	cmd.Stdin = strings.NewReader(`
 local split, err = rex.session.new_split{
   anchor_id = assert(rex.block_id), direction = "horizontal", side = "after", focus = false,
   layout = rex.layout.block{
     flavor = "com.superlogical.terminal.shell", label = rex.args.label,
     options = {command = rex.args.command, env = rex.args.env, shell = "none"},
   },
 }
 if err then error(err, 0) end
 return split`)
	cmd.Stderr = os.Stderr
	b, err := cmd.Output()
	return json.RawMessage(b), err
}
