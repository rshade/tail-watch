# Tasks

## 1. Rotating file

- [x] 1.1 Add the per-monitor rotating line file in `cmd/tail-watch/linelog.go` (append, rotate at 256 KiB, read, remove, drop old lines); verify in `cmd/tail-watch/linelog_test.go`: rotation keeps two files, modes 0600 and 0700, a cut-off line is skipped
- [x] 1.2 Refuse unsafe names and links in `cmd/tail-watch/linelog.go`; verify in `cmd/tail-watch/linelog_test.go` with `.`, `..`, a 300-byte name, and links at the folder, a sibling folder and the file

## 2. Finding changes

- [x] 2.1 Add the change entry, its kinds and the peer comparison in `cmd/tail-watch/changes.go`; verify in `cmd/tail-watch/changes_test.go` with a table of every kind, unknown to known, reordered lists, a name with a newline, a node known only by its key, and a check that the entry has no field outside the spec
- [x] 2.2 Report differences from `cmd/tail-watch/presence.go` after its lock is released, and hold them from a disconnect until `Running`; verify in `cmd/tail-watch/presence_test.go` with the message order recorded on the live stack
- [x] 2.3 Match a change to monitors in `cmd/tail-watch/changes.go`; verify in `cmd/tail-watch/changes_test.go`: IP, full and short DNS name, two monitors on one node, a shared-in node, a node's own hostname, `network: local`, no monitor
- [x] 2.4 Report router moves at the end of a learning round in `cmd/tail-watch/learn.go`; verify in `cmd/tail-watch/classify_test.go` that a move is reported, and that a first router and adding, editing or deleting a monitor are not

## 3. Recording

- [x] 3.1 Add the queue, writer, daily prune and once-a-day warning in `cmd/tail-watch/changes.go`; verify in `cmd/tail-watch/changes_test.go` with a fake clock: 30-day expiry, a full queue does not block, a failed write warns once without contents
- [x] 3.2 Start it from `cmd/tail-watch/main.go` before the bus watch and the learner; verify in `cmd/tail-watch/changes_test.go`: UI on and off record; `--once`, `local_only` and no `state_dir` do not
- [x] 3.3 Read the changes around a monitor, the limit on repeats and the nearby change in `cmd/tail-watch/changes.go`; verify in `cmd/tail-watch/changes_test.go`: a former router, duplicates, 40 flaps, 100 flaps after a failure, the 15-minute edge, and nothing nearby
- [x] 3.4 Document the folder, its size and retention, and that recording follows `state_dir`, in `docs/reference/config.md`, and the new warnings in `docs/how-to/troubleshoot.md`; verify the messages against the code

## 4. API

- [x] 4.1 Add `GET /api/v1/targets/{name}/changes` in `cmd/tail-watch/monitor_api.go`, wrapped by `guardRead` in `cmd/tail-watch/monitor_guard.go`; verify in `cmd/tail-watch/monitor_api_test.go`: shape, `down_since`, empty list, 404, viewer allowed, no role refused
- [x] 4.2 Delete a monitor's changes on delete and keep them on edit in `cmd/tail-watch/monitor_api.go`; verify in `cmd/tail-watch/monitor_api_test.go`, including a write queued before the delete
- [x] 4.3 Document the endpoint in `docs/reference/cli.md`, and what a viewer can now see in `docs/how-to/monitor-ui-roles.md` and `docs/explanation/monitor-ui-risks.md`; verify the path against `cmd/tail-watch/monitor_guard.go`

## 5. Monitor page

- [x] 5.1 Add the wording, timing and highlighting to the pure block of `cmd/tail-watch/ui/detail.js`; verify in `cmd/tail-watch/ui_detail_test.go`: every kind, before, after, `gap`, monitor up
- [x] 5.2 Add the section below Machine in `cmd/tail-watch/ui/detail.js` and `cmd/tail-watch/ui/style.css`; verify in `cmd/tail-watch/ui_detail_browser_test.go`: last on the page, absent when empty, link to the router, one highlighted row, `Show N older` kept across an update, HTML in a name shown as text, no overflow at 390px
- [x] 5.3 Describe the section in `docs/how-to/monitor-ui.md`; verify the text against the page

## 6. Alerts

- [x] 6.1 Add `nearby_change` to the event in `cmd/tail-watch/event.go` and fill it in `cmd/tail-watch/notify.go` for a down and an escalation; verify in `cmd/tail-watch/notify_test.go`: present, absent, not on a recovery, the same after a restart, and sent on time when the read fails
- [x] 6.2 Add the shared sentence in `cmd/tail-watch/event.go`; verify in `cmd/tail-watch/event_test.go`: every kind, five routes, `gap`, and the same cases as the page's wording in `cmd/tail-watch/ui_detail_test.go`
- [x] 6.3 Show it in `cmd/tail-watch/slack.go`, `cmd/tail-watch/teams.go` and `cmd/tail-watch/pagerduty.go`; verify with a new golden file in each of `cmd/tail-watch/testdata/{payload,slack,teams,pagerduty}`, a row in `teamsHeadlineColors` in `cmd/tail-watch/teams_render_test.go`, escaping tests, and no change to existing golden files
- [x] 6.4 Document the field in `docs/reference/payload.md` and the line in `docs/how-to/slack-sink.md`, `docs/how-to/teams-sink.md` and `docs/how-to/pagerduty-sink.md`; verify the examples against the golden files

## 7. Project documents

- [x] 7.1 Update the "One alert per outage" and "An opt-in monitor UI" bullets in the root `README.md`; verify with `go test ./cmd/tail-watch -run TestREADMEAgrees`
- [x] 7.2 Add the changes row to "Data Source of Truth" in `CONTEXT.md`, record "What changed" in `ROADMAP.md`, add the entry to `CHANGELOG.md` saying that recording starts on upgrade when `state_dir` is set, and describe the new files and the traps in D4 and D5 in `CLAUDE.md`; verify with markdownlint

## 8. Validation

- [x] 8.1 Run `go build`, `go vet`, `go test ./...`, `go test -race ./...`, `golangci-lint`, `govulncheck`, `markdownlint-cli2` and `openspec validate add-recent-changes --strict`; verify that all pass and no browser test is skipped
- [x] 8.2 Review the whole branch for security with the questions in the prototype's plan (paths, names, access, stored data, flapping); reproduce each finding before fixing it, and record the result in `design.md`
- [ ] 8.3 Verify on the lab tailnet with `scripts/live-stack.sh`: a dropped route on the page of `nyc-nas` and in a real Slack and Teams alert, a node going offline, a restart of the collector's tailscaled with a route dropped meanwhile, an edit of the router's monitor, and a learned router move; record the result in `design.md` and run `scripts/live-stack.sh down`
