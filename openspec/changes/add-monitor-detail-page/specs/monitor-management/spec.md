# Spec Delta

## ADDED Requirements

### Requirement: Summary endpoint

`GET /api/v1/summary` SHALL return an object keyed by monitor name for every monitor with
a run in the history window. Each value has `ok` (every check's latest run passed),
`latency_ms` (the slowest latest pass, absent when none passed), and `passed` and `total`
over the window. It SHALL need the `viewer` role when authorization is on.

#### Scenario: One of two checks fails

- **WHEN** the latest `icmp` run passed in 2 ms and the latest `tcp:445` run failed
- **THEN** the monitor has `ok: false` and `latency_ms: 2`

#### Scenario: Before the first run

- **WHEN** no check of a monitor has finished
- **THEN** the monitor is not in the object

### Requirement: History endpoint

`GET /api/v1/targets/{name}/history` SHALL return the collector's time as `now`, `checks`
in configured order, each with `check`, `error` when its latest run failed, and `runs`
oldest first (`at`, `ok`, `latency_ms`), and `stats` oldest first (`at`, `host`,
`tailscale`). It SHALL need the `viewer` role when authorization is on. An unknown name
SHALL return 404.

#### Scenario: Viewer reads history

- **WHEN** a `viewer` requests the history of `nyc-nas`, whose `icmp` has run twice
- **THEN** the response is 200 and `icmp` has two runs, the newest last

#### Scenario: Unknown monitor

- **WHEN** no monitor is named `gone`
- **THEN** `GET /api/v1/targets/gone/history` returns 404 with a JSON error

#### Scenario: No role

- **WHEN** authorization is on and the caller has no role
- **THEN** the response is 403 and holds no history
