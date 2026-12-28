# Tasks

## 1. History store

- [x] 1.1 Add `historyStore` (runs per check, the 30-minute window, the 360-run cap, discard on delete and replace) in `cmd/tail-watch/history.go`; verify with `cmd/tail-watch/history_test.go` using `tstest.Clock`: window, cap, failed run without latency, withheld error, and a late result after an edit
- [x] 1.2 Register it as a `resultConsumer` in `cmd/tail-watch/main.go` only when the UI is on; verify in `cmd/tail-watch/history_test.go` that the UI off and `--once` keep nothing, and that a recheck is recorded
- [x] 1.3 Hand each round's figures from `cmd/tail-watch/stats.go` to the store, capped at 120 readings; verify in `cmd/tail-watch/history_test.go` that a failed source and a waiting rate are missing, not zero
- [x] 1.4 Add a benchmark in `cmd/tail-watch/history_test.go` that reports memory for 200 full monitors, and record the figure in this change's `design.md`

## 2. API

- [x] 2.1 Add `GET /api/v1/summary` and `GET /api/v1/targets/{name}/history` in `cmd/tail-watch/monitor_api.go`, wrapped by `guardRead` in `cmd/tail-watch/monitor_guard.go`; verify in `cmd/tail-watch/history_test.go`: shapes, `now`, check order, 404, viewer allowed, no role refused
- [x] 2.2 Document both endpoints in `docs/reference/cli.md` and `docs/how-to/monitor-ui-roles.md`; verify the documented paths against the routes in `monitor_guard.go`

## 3. Root redirect and status page

- [x] 3.1 Serve the status page at `/debug/probes`, redirect `GET /{$}` to `/ui/` with the UI on, keep `/` with it off, and return 404 for unknown paths with it on, in `cmd/tail-watch/main.go`; verify in `cmd/tail-watch/ui_flag_test.go`
- [x] 3.2 Set the status page's `Content-Security-Policy` in `cmd/tail-watch/ui_serve.go`; verify the header in `cmd/tail-watch/ui_serve_test.go`, and in `cmd/tail-watch/ui_detail_browser_test.go` that the page makes no request to another origin
- [x] 3.3 Update `docs/reference/cli.md`, `docs/how-to/deploy.md`, `docs/tutorial/first-monitor.md`, `docs/how-to/troubleshoot.md` and `docs/explanation/monitor-ui-risks.md` for the new paths; verify with `grep -rn "status page" docs`

## 4. UI

- [x] 4.1 Move the shared helpers and the `stats` block from `cmd/tail-watch/ui/app.js` to `cmd/tail-watch/ui/lib.js` with no behavior change; verify that `ui_stats_test.go` and the other extracted-block tests pass after pointing them at the new file
- [x] 4.2 Add the pure block of `cmd/tail-watch/ui/detail.js` (fragments, median, ages, attention grouping, trend points with gaps); verify in `cmd/tail-watch/ui_detail_test.go`
- [x] 4.3 Add the monitor page in `cmd/tail-watch/ui/detail.js`, `cmd/tail-watch/ui/index.html` and `cmd/tail-watch/ui/style.css`; verify in `cmd/tail-watch/ui_detail_browser_test.go`: open from the list, reload, Back, deleted monitor, failing check first, attention group present and absent, link to the parent, exporter text inserted as text
- [x] 4.4 Open the monitor page for `#<name>`; verify in `cmd/tail-watch/ui_detail_browser_test.go` by opening `/#<name>` through the redirect, and a monitor named `routes`
- [x] 4.5 Replace the Stats button and row with the Stats column, sort the list, and hide an unused Site column, in `cmd/tail-watch/ui/app.js`, `cmd/tail-watch/ui/index.html` and `cmd/tail-watch/ui/style.css`; verify by rewriting `cmd/tail-watch/ui_stats_browser_test.go`: bars visible on load, exporter not running, order, focus kept across an update
- [x] 4.6 Name the right fix for a refused source in `cmd/tail-watch/ui/lib.js`; verify in `cmd/tail-watch/ui_stats_test.go` that Host names `node_exporter` only and Tailscale names `tailscale set --webclient` only
- [x] 4.7 Check 390px width, dark mode, and a failed run without color in `cmd/tail-watch/ui_detail_browser_test.go`; verify that the page is no wider than the viewport
- [x] 4.8 Update `docs/how-to/monitor-ui.md`, `docs/how-to/target-stats.md` and `docs/reference/stats.md`, and retake `docs/images/monitor-ui-list.png` from the live stack; verify the documented steps against the page

## 5. Alert links

- [x] 5.1 Say in `docs/how-to/slack-sink.md`, `docs/how-to/teams-sink.md`, `docs/how-to/pagerduty-sink.md` and `docs/reference/config.md` that the link opens the monitor's page when the UI is on; verify that the Slack, Teams and PagerDuty golden files are unchanged

## 6. Project documents

- [x] 6.1 Add the opening paragraph to "Core Architectural Identity" and remove the "Not an NMS" entry in `CONTEXT.md`, and replace the matching line in `ROADMAP.md`, with the text in design D1; add the done item, the unchecked item for a configurable window with on-disk storage, and the note about the status page's CDN script; verify with `grep -n "NMS" CONTEXT.md ROADMAP.md` that no reference to the removed entry is left
- [x] 6.2 Update the "An opt-in monitor UI" and "Prometheus metrics" bullets and the Quickstart status page sentence in the root `README.md`; verify with `go test ./cmd/tail-watch -run TestREADMEAgrees`
- [x] 6.3 Update `CHANGELOG.md`, with the `/` change and the removed Stats button marked as breaking, and `CLAUDE.md`; verify that `CLAUDE.md` no longer describes the Stats button or an `app.js` stats block

## 7. Validation

- [x] 7.1 Run `go build`, `go vet`, `go test ./...`, `go test -race ./...`, `golangci-lint`, `govulncheck`, `markdownlint-cli2` and `openspec validate add-monitor-detail-page --strict`; verify that all pass and no browser test is skipped
- [x] 7.2 Verify on the lab tailnet with `scripts/live-stack.sh`: a page with both sources, a stopped exporter leaving a gap, and an alert link through the redirect; record the result in `design.md`
