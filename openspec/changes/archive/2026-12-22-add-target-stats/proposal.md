# Proposal

## Why

When a monitor is down or slow, the next question is what the machine was doing: was its
disk full, is the subnet router dropping packets by policy, is its traffic on DERP.
Operators already run `node_exporter`, and tailscaled already serves its own client
metrics on port 5252. tail-watch can reach both over the tailnet it is already probing,
and show the current values beside the monitor, with no agent and no database.

## What Changes

- Add an optional `stats` list to a YAML target. Each entry names an exporter the
  operator already runs: `node_exporter[:<port>]` (default port `9100`) or `tailscale`
  (tailscaled client metrics on port `5252`). Nothing is read unless it is listed.
- Read each listed source every 15 seconds, through `netEnv`, with bounded time, size and
  concurrency. Keep the last two readings in memory, enough to turn counters into rates.
- Add `GET /api/v1/stats`, readable by a `viewer`, and a `stats` field on monitor list
  entries.
- Add a **Stats** button to the monitor rows that have sources. It opens a row with three
  lines: Node (from the LocalAPI), Host (`node_exporter`) and Tailscale (client metrics).
- A reading never changes an alert state, sends an event, or runs a probe. A source that
  cannot be read shows the reason.
- Change the "Not an NMS" boundary in `CONTEXT.md` to allow current readings from
  exporters the operator already runs, and nothing more.

This delivers no existing ROADMAP.md item. It adds one, marked done on archive.

## Capabilities

### New Capabilities

- `target-stats`: what is read, from where, how often, within which bounds, what each
  figure means, and the guarantee that readings never affect alerting.

### Modified Capabilities

- `collector-config`: adds the `stats` target key and its validation.
- `monitor-management`: adds `GET /api/v1/stats` and the `stats` field of a list entry.
- `monitor-ui`: adds the Stats button and row.

### Non-goals

- History, charts, or any stored time series. Prometheus and Grafana do that.
- Alerts or thresholds on a reading. Alertmanager does that.
- Re-exporting readings on `/metrics`.
- Querying a Prometheus server. The source list leaves room for it as a later change.
- `stats` on monitors created in the UI. They are rejected as an unknown field today, and
  a later change can add them to the form.
- An agent, SNMP, `windows_exporter`, or arbitrary metric names.
- Related ROADMAP.md items: `target.degraded`, HA subnet router redundancy visibility,
  Read-only Tailnet Status Board, Tailscale Services and Exit Node awareness.

## Impact

- **Code:** new `cmd/tail-watch/stats.go` (sources, reading loop) and
  `cmd/tail-watch/stats_figures.go` (metrics to figures); `config.go`, `alert.go`
  (`copyTarget`), `main.go`, `monitor_api.go`, `monitor_guard.go`, `ui/app.js`,
  `ui/style.css`.
- **Tests:** `stats_test.go`, `stats_figures_test.go`, `ui_stats_test.go`,
  `ui_stats_browser_test.go`, `live_stack_demo_test.go`.
- **Docs:** new `docs/how-to/target-stats.md` and `docs/reference/stats.md`;
  `docs/README.md`, `docs/reference/config.md`, `docs/reference/cli.md`,
  `docs/how-to/acls.md`, `docs/how-to/monitor-ui.md`, `docs/how-to/troubleshoot.md`,
  `docs/contributing/live-notification-test.md`, `CONTEXT.md`, `ROADMAP.md`,
  `CHANGELOG.md`, `CLAUDE.md`.
- **Root README.md:** changes the "An opt-in monitor UI" bullet under "What you get",
  which gains machine and router stats. No check type, sink type, failure layer or alert
  state is added.
- **Dependencies:** no new module. `github.com/prometheus/common` moves from indirect to
  direct. It is already linked through `promhttp`. See design D7.
