# Tasks

## 1. Config

- [x] 1.1 Add `Target.Stats`, the `stats` YAML key, `parseStatsSource` and placement validation in `cmd/tail-watch/stats.go` and `cmd/tail-watch/config.go`; clone it in `copyTarget` in `cmd/tail-watch/alert.go`
- [x] 1.2 Test accepted forms, every rejection, and `local_only` in `cmd/tail-watch/stats_test.go`

## 2. Reading and figures

- [x] 2.1 Add per-series increases, rates and the host, Tailscale and node figures in `cmd/tail-watch/stats_figures.go`
- [x] 2.2 Test every figure, missing metrics, first reading, counter reset and new series in `cmd/tail-watch/stats_figures_test.go`
- [x] 2.3 Add `statsReader` (schedule, limits, failure reasons, transition logging) in `cmd/tail-watch/stats.go`
- [x] 2.4 Test addresses, name resolution, each failure reason, redirect, size limit, schedule and logging in `cmd/tail-watch/stats_test.go`

## 3. API and wiring

- [x] 3.1 Start the reader only with the UI on, and warn otherwise, in `cmd/tail-watch/main.go`; add `GET /api/v1/stats` in `cmd/tail-watch/monitor_guard.go` and the list field in `cmd/tail-watch/monitor_api.go`
- [x] 3.2 Test the endpoint, its role check, the list field and the refused create body in `cmd/tail-watch/stats_test.go`

## 4. UI

- [x] 4.1 Add the pure `stats` block, Stats button and row in `cmd/tail-watch/ui/app.js` and `cmd/tail-watch/ui/style.css`
- [x] 4.2 Test the pure block in `cmd/tail-watch/ui_stats_test.go`, and collapse, focus, escaping and narrow layout in `cmd/tail-watch/ui_stats_browser_test.go`

## 5. Live stack

- [x] 5.1 Add `node_exporter` fixtures to `cmd/tail-watch/testdata/compose.live-notify.yaml` and `scripts/live-stack.sh`, and `stats` to `cmd/tail-watch/testdata/live-stack-demo.yaml`; require both sources in `cmd/tail-watch/live_stack_demo_test.go`

## 6. Docs

- [x] 6.1 Write `docs/how-to/target-stats.md` (requirements, setup, verify) and `docs/reference/stats.md` (every figure, limit and failure reason)
- [x] 6.2 Update `docs/README.md`, `docs/reference/config.md`, `docs/reference/cli.md`, `docs/how-to/acls.md`, `docs/how-to/monitor-ui.md`, `docs/how-to/troubleshoot.md` and `docs/contributing/live-notification-test.md`
- [x] 6.3 Update the UI bullet under "What you get" in the root `README.md`
- [x] 6.4 Update `CONTEXT.md`, `ROADMAP.md`, `CHANGELOG.md` and `CLAUDE.md`

## 7. Validation

- [x] 7.1 Run `go build`, `go vet`, `go test ./...`, `go test -race`, `golangci-lint`, `govulncheck`, `markdownlint-cli2` and `openspec validate add-target-stats --strict`
- [x] 7.2 Verify on the lab tailnet with `scripts/live-stack.sh` and record the result in `design.md`
