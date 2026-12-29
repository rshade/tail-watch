# Proposal

## Why

A node going offline is a common reason for a failed check, and it is the change a down alert
usually leaves out. Tailscale reports it some seconds after the node stops answering, so it
is recorded after the failure started, and an alert names only earlier changes. In the live
run of 2026-12-29 a stopped node failed its first check after 2 s, was reported offline 14 s
after that, and its alert went out 2 s later without saying so.

## What Changes

- A down alert can name a monitored node that was reported offline after the failure started,
  if the report is in by the time the alert is built, comes within 2 minutes of the start, and
  the node is not back online. This covers the monitor's own node and its subnet router.
- Such a line reads `Changed nearby: build-box went offline, reported 14s later`.
- The alert still names one change, the one closest to the start of the failure.
- Only `offline` counts after the start. Any other change still has to come before it.
- An alert still never waits. A report that comes after the alert is only on the monitor page.

No config key, payload field or file changes. `nearby_change.at` can now be later than
`since`.

## Capabilities

### New Capabilities

None.

### Modified Capabilities

- `tailnet-changes`: "Nearby change" also accepts a late offline report.
- `notification-events`: "Nearby change in a down event" and "Wording of a nearby change"
  cover it.

Both requirements come from `add-recent-changes`, which has to be archived first.

## Impact

- **Code:** the lookup in `cmd/tail-watch/changes.go` and the sentence in
  `cmd/tail-watch/event.go`. Slack, Teams and PagerDuty share that sentence. The monitor page
  already shows late changes and does not change.
- **Docs:** `docs/reference/payload.md`, the three sink how-to pages, `CHANGELOG.md` and
  `CLAUDE.md`.
- **Root README.md:** one claim changes, in the features list: an alert names what changed
  "just before" a failure.
- **ROADMAP.md:** delivers no item. It finishes "What changed", which `add-recent-changes`
  ticks. New node suggestions, the live tailnet map and the read-only MCP server are not
  part of this.
