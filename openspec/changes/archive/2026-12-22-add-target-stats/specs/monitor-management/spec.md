# monitor-management Delta

## ADDED Requirements

### Requirement: Stats endpoint

`GET /api/v1/stats` SHALL return an object keyed by target name with the latest stats of
every target that has been read. Each value has `at` and any of `node`, `host` and
`tailscale`. A source that failed has `error` and, for `http_status`, `detail`. It SHALL
need the `viewer` role when authorization is on, and SHALL be read-only.

#### Scenario: Viewer reads stats

- **WHEN** a caller with the `viewer` role requests `/api/v1/stats`
- **THEN** the response is `200` with the stats

#### Scenario: No role

- **WHEN** authorization is on and the caller has no role
- **THEN** the response is `403`

#### Scenario: No target has stats

- **WHEN** no target lists `stats`
- **THEN** the response is `200` with `{}`

### Requirement: Stats sources in the monitor list

An entry of `GET /api/v1/targets` SHALL carry `stats`, the list of source names configured
on that target, and SHALL omit it when there are none. A create or replace body that
contains `stats` SHALL be refused.

#### Scenario: Target with stats

- **WHEN** a YAML target has `stats: ["node_exporter:9101"]`
- **THEN** its entry has `"stats": ["node_exporter:9101"]`

#### Scenario: UI monitor cannot set stats

- **WHEN** an editor posts a monitor with `"stats": ["node_exporter"]`
- **THEN** the response is `400` and nothing is saved
