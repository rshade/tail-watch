# Tasks

## 1. Lookup

- [x] 1.1 Accept a late offline report in `nearby` in `cmd/tail-watch/changes.go`: `offline` only, at most 2 minutes after the start, node not back online, closest change wins, earlier wins a tie; verify in `cmd/tail-watch/changes_test.go` with every scenario of the `tailnet-changes` delta and both limits
- [x] 1.2 Tie the 2 minutes to `NEAR_AFTER_MS` in `cmd/tail-watch/ui/detail.js`; verify with a test in `cmd/tail-watch/ui_detail_test.go` that fails when they differ

## 2. Alert

- [x] 2.1 Word a late report in `nearbyText` in `cmd/tail-watch/event.go`; verify in `cmd/tail-watch/event_test.go`: `reported 14s later`, `reported just after`, minutes, and no `or earlier` with `gap`
- [x] 2.2 Test the whole path in `cmd/tail-watch/notify_nearby_test.go`: a report before the alert is in the event, one after it is not and sends nothing, and an escalation hours later does not name an offline report from the time in between
- [x] 2.3 Add an offline case to the golden files in `cmd/tail-watch/testdata/{payload,slack,teams,pagerduty}` and a row in `cmd/tail-watch/teams_render_test.go`; verify that no existing golden file changes

## 3. Documentation

- [x] 3.1 Update `nearby_change` in `docs/reference/payload.md` (which changes count, `at` can be later than `since`, the second wording); verify against the golden payload
- [x] 3.2 Update the "Changed nearby" paragraph in `docs/how-to/slack-sink.md`, `docs/how-to/teams-sink.md` and `docs/how-to/pagerduty-sink.md`; verify the examples against the golden files
- [x] 3.3 Update the sentence in the features list of the root `README.md`; verify `TestREADMEAgrees` passes
- [x] 3.4 Update the recent changes entry in `CHANGELOG.md` and the `nearby_change` note in `CLAUDE.md`; verify with markdownlint

## 4. Validation

- [x] 4.1 Run `go build`, `go vet`, `go test -race ./...`, `golangci-lint run ./...`, `govulncheck ./...`, markdownlint and `openspec validate name-offline-node-in-alert --strict` on `cmd/tail-watch/`, `docs/` and `openspec/`; all pass
- [ ] 4.2 Run it on the lab tailnet with `scripts/live-stack.sh`: stop a monitored node, then a subnet router, each with an alert that goes out after the report; record both delays and the alert text in `openspec/changes/name-offline-node-in-alert/design.md`

## Workflow follow-up

- 4.2 is open for the router half: Tailscale did not report the lab router offline in five outages (see the live run in `design.md`).
- Archive `add-recent-changes` before this change.
