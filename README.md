# rex-calendar

A read-only day, week and month calendar for terminal panes. Agents publish through a JSON CLI. Multiple processes on one host can use the same calendar without a daemon. Rex is optional. The calendar does not run scheduled jobs or publish to social networks.

![Week view with a noon cross-post selected and a reminder to finish the TikTok draft](docs/media/week.png)

[Day view](docs/media/day.png) · [Month view](docs/media/month.png) · [Download the demo (MP4, 19s)](https://raw.githubusercontent.com/idoru/rex-calendar/main/docs/media/demo.mp4)

<details>
<summary>Watch the calendar update as a post goes live</summary>

The noon post is already live on X and Instagram. Open the event to see the step left on TikTok. When another process marks that destination posted, the calendar refreshes automatically.

![Terminal demo switching from week to day, opening the draft instructions, then showing the updated status in month and week views](docs/media/demo.gif)

</details>

## Install

Download the macOS or Linux archive for your architecture from [Releases](https://github.com/idoru/rex-calendar/releases). Verify it as described below, extract it and put `rex-calendar` on your `PATH`. Or use Go 1.27.5 or later.

```sh
go install github.com/idoru/rex-calendar@latest
```

## Schedule a post

```sh
rex-calendar add --calendar social --id night-drive \
  --at 2026-12-27T12:00:00-05:00 --title 'Night Drive – Rooftop cut' \
  --targets X,Instagram,TikTok

rex-calendar update night-drive --calendar social --target X --status posted
rex-calendar update night-drive --calendar social --target Instagram --status posted
rex-calendar update night-drive --calendar social --target TikTok \
  --status needs_attn --note 'Choose the sound and post from drafts.'

rex-calendar view --calendar social --date 2026-12-27 --zone America/New_York
```

To open a right-hand split, use `rex block ls -A --short=false` and `rex ls --json` to identify the anchor pane and session. Substitute the IDs below. The embedded Lua launcher uses the same executable and database on the local Rex host and keeps focus on the anchor.

```sh
rex-calendar open -s SESSION_ID -b BLOCK_ID --calendar social --view week
```

| Control | Effect |
| --- | --- |
| D, W, M or Tab | Change views |
| Left / right, T | Move by one period or return to today |
| Up / down or wheel | Select events, move between dates in month view, scroll details |
| Enter, Esc | Inspect event or open a day, return or clear filter |
| 1–4, A | Filter by status in header order, or toggle needs attention |
| Q | Quit |

Click tabs, dates, events or navigation controls. Weeks begin Sunday. The display defaults to local time. Use `--zone` with an IANA name to override it. Windows smaller than 40 columns by 15 rows need resizing.

## Publishing from an agent

All data commands return JSON. Errors go to stderr with a nonzero exit. Use `--calendar NAME` on every command for a named calendar (default `default`). IDs, calendar names, statuses and workflow names start with an ASCII letter or digit and allow letters, digits, dots, underscores and hyphens up to 128 characters.

- `add` generates an ID unless given `--id`. Use a stable ID to make a retried write safe.
- `put` reads one complete event from stdin, up to 1 MiB. A new record starts at revision 1. An identical retry with the same ID returns the current record.
- `get ID`, `list` and `history ID` return the latest event, a chronological array, and the complete revision log, respectively.
- For replacements, pass the current `revision` in the `put` document. For partial changes use `update ID --revision N` with `--at`, `--status`, `--target` or `--note`. A new target status clears the previous note unless you supply a new one. Fetch again on conflicts.
- `delete ID --revision N` records a permanent tombstone. History remains available and the ID cannot be reused.

Times require RFC 3339 offsets and are stored in UTC. Generic events can omit targets and use any status, defaulting to `pending`. With targets, the first matching priority determines the event badge — `needs_attn`, `posting`, `pending`, first custom status, then `posted`. Built-in filters use the overall badge.

## Optional workflow buttons

With [rex-interact](https://github.com/idoru/rex-interact) installed, register its README's `review` workflow. Then publish an event with an action.

```sh
rex-calendar put --calendar social <<'JSON'
{
  "id": "teaser-2",
  "title": "Review the second cut",
  "at": "2026-12-27T17:00:00Z",
  "source": "publisher",
  "description": "Check the caption and sound.",
  "metadata": {"asset": "take-02"},
  "targets": [{"name": "TikTok", "status": "needs_attn"}],
  "actions": [{"label": "Review draft", "workflow": "review"}]
}
JSON
rex-calendar view --calendar social --date 2026-12-27 --view day --interact
```

In details, click a button or press its number. Up to nine actions can reference registered forms. The opt-in integration runs `rex-interact run NAME --once --context JSON` with `calendar`, `event_id`, `revision` and a one-based `action` number. The worker should fetch the current event and compare revisions before acting. No event can supply a shell command. Submitting a form leaves the event untouched until an agent explicitly updates it.

## Storage

SQLite uses WAL in `$XDG_DATA_HOME/rex-calendar/calendar.db` (default `~/.local/share/rex-calendar/calendar.db`). Override with `REX_CALENDAR_DB`. Use local disk on a single host. The UI polls SQLite's data version once per second. Each change appends a full event snapshot. History and metadata are plaintext, so keep secrets elsewhere. Back up with SQLite's backup command or close all clients before copying.

## Verify a release

Download the archive, `SHA256SUMS` and `SHA256SUMS.sigstore.json` into one directory. With Cosign 3 and GitHub CLI installed, verify the signed manifest, the selected archive's hash, and its GitHub build provenance. Substitute your version and platform.

```sh
set -e
version=v0.1.0
archive="rex-calendar_${version}_darwin_arm64.tar.gz"
cosign verify-blob --bundle SHA256SUMS.sigstore.json \
  --certificate-identity "https://github.com/idoru/rex-calendar/.github/workflows/release.yml@refs/tags/$version" \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com SHA256SUMS
grep -F "  ./$archive" SHA256SUMS | shasum -a 256 -c -
gh attestation verify "$archive" --repo idoru/rex-calendar
```

## Develop

```sh
go mod download
go test -race ./...
go vet ./...
golangci-lint run
go build .
```

CI checks module hygiene, code, workflows and known vulnerabilities. After merging a passing PR, maintainers tag a commit on `main` with `vMAJOR.MINOR.PATCH`. Release checks run again before building. Only the separate publishing job receives signing and release permissions.

[MIT](LICENSE)
