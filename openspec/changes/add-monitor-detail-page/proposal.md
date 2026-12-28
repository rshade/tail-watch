# Proposal

## Why

An alert link opens a raw debug table that shows every probe, and nothing on it jumps to
the monitor that failed. The monitor UI hides machine figures behind a button and shows
only the current value, so an operator cannot tell a disk that is filling from one that
has always been full. Someone who follows an alert needs one page about one monitor, with
what needs attention first and the last half hour beside it.

## What Changes

- Add a page for each monitor at `/ui/#monitor/<name>`: its state, its checks with recent
  runs, and its Node, Host and Tailscale figures. Figures that need attention come first.
- Show a Stats column in the monitor list at all times: latency and recent passes for
  every monitor, plus CPU, memory and disk bars where `node_exporter` is read.
- **BREAKING** (UI only): remove the Stats button and the row it opens.
- Keep 30 minutes of check runs and stats readings in memory while the UI is on, and add
  `GET /api/v1/summary` and `GET /api/v1/targets/{name}/history` for viewers.
- List `DOWN` monitors first, then `SUPPRESSED`, and hide the Site column when no monitor
  has a site.
- **BREAKING**: with the UI on, `/` redirects to `/ui/`. The prober status page is always
  at `/debug/probes`, and stays at `/` as well when the UI is off.
- Make existing alert links work. `<status_url>/#<target>` follows the redirect and opens
  that monitor's page. The Slack, Teams and PagerDuty sinks do not change.
- Send a `Content-Security-Policy` with the prober status page that blocks the unpinned
  script and stylesheet it loads from a public CDN. Column sorting there stops working.
- Say how to fix a `refused` source by its kind. Today a Host failure also suggests
  `tailscale set --webclient`, which does not fix it.
- **Remove the "Not an NMS" boundary from `CONTEXT.md`**, which says "No history, no
  graphs" for these readings, and open that file with what tail-watch is: lightweight
  monitoring and notification for the nodes on a tailnet, that shows enough about one
  monitor to help answer its alert and leaves dashboards and long-term history to tools
  like Grafana. Design D1 has the exact text and what the removal no longer rules out.

This delivers no existing ROADMAP.md item. It adds one, marked done on archive, and a
second, unchecked item for a configurable window with on-disk storage.

## Capabilities

### New Capabilities

- `monitor-history`: which check runs and readings are kept, for how long, within which
  bounds, and the guarantee that they never affect alerting.

### Modified Capabilities

- `monitor-ui`: adds the monitor page and the Stats column, removes the Stats button and
  row, changes list order, `/`, and the wording of a refused source.
- `monitor-management`: adds the summary and history endpoints.
- `ui-authorization`: lets `viewer` read both.
- `collector-runtime`: moves the prober status page and adds its response headers.
- `target-stats`: readings may be kept for the history window, still only in memory.

### Non-goals

- A configurable window, or history that survives a restart. Both are a later change,
  which also has to choose a storage engine under the dependency rule in `CONTEXT.md`.
- Alerts or thresholds on a reading, and exporting readings on `/metrics`.
- Charts across monitors, zooming, or choosing a time range. Grafana does that.
- Changing the link format of any sink.
- Editing or deleting a monitor from its page. The list keeps those controls.
- Fixing the "Median" on the prober status page. It is wrong in `tailscale.com/prober`,
  which takes the middle of an unsorted list. Report it there.
- Related ROADMAP.md items: `tail-watch diagnose` and its UI drawer, GitOps config export,
  Read-only Tailnet Status Board.

## Impact

- **Stacked on** `add-target-stats`, which is not merged upstream. This change edits code
  and requirements that exist only there.
- **Code:** new `cmd/tail-watch/history.go`, `cmd/tail-watch/ui/lib.js` and
  `cmd/tail-watch/ui/detail.js`; `main.go`, `stats.go`, `monitor_api.go`,
  `monitor_guard.go`, `ui_serve.go`, `ui/app.js`, `ui/index.html`, `ui/style.css`.
- **Tests:** new `history_test.go`, `ui_detail_test.go`, `ui_detail_browser_test.go`;
  `ui_stats_test.go`, `ui_stats_browser_test.go`, `ui_serve_test.go`, `ui_flag_test.go`.
- **Docs:** `docs/how-to/monitor-ui.md`, `docs/how-to/target-stats.md`,
  `docs/how-to/deploy.md`, `docs/how-to/monitor-ui-roles.md`,
  `docs/how-to/troubleshoot.md`, `docs/how-to/slack-sink.md`,
  `docs/how-to/teams-sink.md`, `docs/how-to/pagerduty-sink.md`,
  `docs/tutorial/first-monitor.md`, `docs/reference/stats.md`, `docs/reference/cli.md`,
  `docs/reference/config.md`, `docs/explanation/monitor-ui-risks.md`,
  `docs/images/monitor-ui-list.png`, `CONTEXT.md`, `ROADMAP.md`, `CHANGELOG.md`,
  `CLAUDE.md`.
- **Root README.md:** changes the "An opt-in monitor UI" and "Prometheus metrics" bullets
  under "What you get", and the status page sentence under "Quickstart". No check type,
  sink type, failure layer or alert state is added.
- **Dependencies:** none.
