# Spec Delta

## ADDED Requirements

### Requirement: Status page loads nothing external

Responses with the prober status page SHALL send a `Content-Security-Policy` that permits
only the page's own inline styles, and no script, style, image or connection from any
origin.

#### Scenario: Page asks for a CDN script

- **WHEN** a browser opens `/debug/probes`
- **THEN** no request goes to another origin, no script runs, and the table is readable

## MODIFIED Requirements

### Requirement: HTTP endpoints

tail-watch SHALL serve on the configured listen address: `/debug/probes` as the prober
status page listing every check with its latest result, `/metrics` in Prometheus text
format, and `/healthz` returning `200 ok` while the process is serving. When the UI is on
it SHALL also serve `/ui/` and `/api/v1/`, and `/` SHALL redirect to `/ui/`. When the UI is
off, `/ui/` and `/api/v1/` SHALL return 404 and `/` SHALL also serve the status page.

#### Scenario: Status page

- **WHEN** an operator opens `/debug/probes`, or `/` with the UI off
- **THEN** the page lists every target/check pair with its recent result and
  latency

#### Scenario: Health endpoint

- **WHEN** a client requests `/healthz`
- **THEN** the response is status 200 with body `ok`

#### Scenario: UI endpoints only when on

- **WHEN** the collector runs without the UI and a client requests `/api/v1/targets`
- **THEN** the response is 404

#### Scenario: Unknown path with the UI on

- **WHEN** the UI is on and a client requests `/no-such-page`
- **THEN** the response is 404 and not a redirect
