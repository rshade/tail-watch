# Proposal

## Why

When a monitor goes down, the first question is "what changed?". The answer is often on the
tailnet (a router stopped serving a route, a node went offline, a key expired) and
tail-watch already sees it on the IPN bus, but throws it away. An operator has to
reconstruct it from the admin console while the alert is open.

## What Changes

- tail-watch records what changes on the tailnet around each monitor: its node joining,
  leaving, going online or offline, changing its served routes, tags or key expiry, and the
  monitor moving to another subnet router. It keeps them for 30 days in
  `<state_dir>/monitors/<monitor>/`.
- A node that no monitor points at is never recorded.
- The monitor page gets a **Recent changes** section at the bottom, with the last 24 hours
  for the monitor and its subnet router. The change closest to a failure is highlighted.
- `target.down` events gain an additive `nearby_change` field: the closest change in the 15
  minutes before the failure. Slack, Teams and PagerDuty show it as one line, for example
  `Changed nearby: nyc-router stopped serving 10.10.53.0/24, 7s before`. The wording says
  what happened before a failure, never what caused it.
- `GET /api/v1/targets/{name}/changes`, for the `viewer` role.
- Recording runs with the UI on or off, whenever `collector.state_dir` is set. It starts on
  upgrade and has no switch of its own.

Not in this change, although `ROADMAP.md` lists them: new node suggestions, the live tailnet
map, the read-only MCP server, and a history window that survives a restart. The first two
build on what this records, and the last can reuse its files.

## Capabilities

### New Capabilities

- `tailnet-changes`: what counts as a change around a monitor, what is recorded and never
  recorded, how long it is kept, and which change is close enough to a failure to mention.

### Modified Capabilities

- `notification-events`: `target.down` carries `nearby_change`.
- `slack-sink`: a down message shows the nearby change.
- `teams-sink`: a down card shows the nearby change.
- `pagerduty-sink`: a trigger's `custom_details` include the nearby change.
- `monitor-ui`: the monitor page has a Recent changes section.
- `monitor-management`: the changes endpoint, and what a delete and an edit do to a
  monitor's changes.
- `ui-authorization`: `viewer` allows the changes endpoint.
- `notification-delivery`: the list of what files in `state_dir` hold.

## Impact

- **Code:** two new files in `cmd/tail-watch/` (the change log and its rotating file);
  `presence.go`, `learn.go`, `main.go`, `notify.go`, `event.go`, `slack.go`, `teams.go`,
  `pagerduty.go`, `monitor_api.go`, `monitor_guard.go` and `ui/detail.js`. No new dependency.
- **Disk:** at most about 512 KiB per monitor.
- **Payload:** additive within `version: 1`. Golden files gain a case; existing ones do not
  change.
- **Privacy:** a `viewer` can see up to 24 hours of past routes, tags, online times and key
  expiry dates, which `/api/v1/peers` does not show. A sink hears one of them per alert.
- **README.md:** the "One alert per outage" and "An opt-in monitor UI" bullets change. No
  check type, sink type, failure layer or alert state changes.
- **ROADMAP.md:** delivers "What changed" under Immediate Focus.
