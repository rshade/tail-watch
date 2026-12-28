# monitor-ui Delta

## ADDED Requirements

### Requirement: Stats row

A monitor with stats sources SHALL have a **Stats** button, for viewers and editors. The
row it opens is closed when the page loads, and SHALL show a line each for Node, Host and
Tailscale when that part exists. An absent figure SHALL be left out, except that a rate
waiting for its second reading shows `…`.

#### Scenario: Collapsed by default

- **WHEN** the page loads with 6 monitors that have stats
- **THEN** no stats row is visible and each of the 6 has a Stats button with
  `aria-expanded="false"`

#### Scenario: Monitor without stats

- **WHEN** a monitor has no stats sources
- **THEN** its row has no Stats button

#### Scenario: Before the first reading

- **WHEN** a stats row is opened before its target has been read
- **THEN** it shows `Waiting for the first reading.`

### Requirement: Stats row updates in place

An open stats row SHALL update without a page reload, SHALL stay open across updates, and
SHALL NOT rebuild the monitor rows, so keyboard focus is kept.

#### Scenario: Focus is kept

- **WHEN** a keyboard user has focus on a Stats button and new figures arrive
- **THEN** the figures change and the focus stays on that button

### Requirement: Stats read failures in the UI

A source that failed SHALL show `unavailable` and a plain reason with the likely fix, such
as the tailnet policy for `timeout` and the exporter or `tailscale set --webclient` for
`refused`. Text from an exporter MUST be inserted as text, never as HTML.

#### Scenario: Blocked by policy

- **WHEN** the Host source reports `timeout`
- **THEN** the Host line says it timed out and to check the grant for that port

#### Scenario: Stats request fails

- **WHEN** `GET /api/v1/stats` fails after figures were shown
- **THEN** open stats rows show `Current figures are unavailable.` and no old figures, and
  the figures return after the next request that succeeds

#### Scenario: Partly available

- **WHEN** Host reports `refused` and Tailscale was read
- **THEN** the Host line shows the reason and the Tailscale line shows its figures

### Requirement: Stats emphasis

Color SHALL be advisory and never the only signal: the number is always shown. Meters
change at 75% and 90%. Unapproved routes, policy drops, send errors, health warnings, a
key expiring within 14 days, and IP forwarding off on a node that is primary for a route
SHALL be emphasized.

#### Scenario: Forwarding off on a router

- **WHEN** a node is primary for `10.20.0.0/16` and `ip_forwarding` is false
- **THEN** the Host line shows `IP forwarding off`, emphasized

### Requirement: Stats row on a narrow screen

At 940px and below, where monitor rows become cards, a stats row SHALL stack its titles
above its figures and SHALL NOT overlap text or make the page scroll sideways.

#### Scenario: Phone width

- **WHEN** a stats row is open at a width of 390px
- **THEN** the page is no wider than the viewport
