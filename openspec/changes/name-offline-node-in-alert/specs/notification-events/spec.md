# Spec Delta

## MODIFIED Requirements

### Requirement: Nearby change in a down event

A `target.down`, including one from an escalation, SHALL carry `nearby_change` when the
failure has a nearby change (see `tailnet-changes`) at the time the event is built: `monitor`,
`at`, `node` and `kind`, and `added`, `removed`, `expires`, `expired`, `from`, `to` and `gap`
where they apply. No other event SHALL carry it, and an event SHALL NOT wait for one.

#### Scenario: Router dropped the route

- **WHEN** `nyc-nas` goes DOWN and `nyc-router` stopped serving `10.10.53.0/24` 7 seconds
  before the failure started
- **THEN** the payload has `"nearby_change": {"monitor": "nyc-router", "kind": "routes",
  "removed": ["10.10.53.0/24"], ...}`

#### Scenario: Offline report before the alert

- **WHEN** `build-box` starts failing, its node is reported offline 14 seconds later, and it
  goes DOWN 2 seconds after that
- **THEN** the payload has `"nearby_change": {"monitor": "build-box", "kind": "offline", ...}`
  with an `at` 14 seconds after `since`

#### Scenario: No nearby change

- **WHEN** a monitor goes DOWN and nothing changed around it
- **THEN** the payload has no `nearby_change` key

#### Scenario: Change reported late

- **WHEN** Tailscale reports a node offline 16 seconds after its monitor went DOWN
- **THEN** the event was sent without a nearby change, and no second event is sent for it

#### Scenario: Recovery

- **WHEN** an incident whose down event had a nearby change recovers
- **THEN** the `target.recovered` payload has no `nearby_change` key

### Requirement: Wording of a nearby change

Where a sink shows a nearby change as text, it SHALL be `Changed nearby: <monitor>
<change>, <time> before`, followed by `or earlier` when `gap` is true. For a change recorded
after the failure started, the time SHALL read `reported <time> later` instead, with nothing
added for `gap`. At most three routes or tags SHALL be named in each direction, followed by
`and N more`.

#### Scenario: Dropped route

- **WHEN** `nyc-router` stopped serving `10.10.53.0/24` 7 seconds before the failure
- **THEN** the text is
  `Changed nearby: nyc-router stopped serving 10.10.53.0/24, 7s before`

#### Scenario: Reported after the failure started

- **WHEN** `build-box` was reported offline 14 seconds after the failure started
- **THEN** the text is `Changed nearby: build-box went offline, reported 14s later`

#### Scenario: Reported right after

- **WHEN** `build-box` was reported offline less than 2 seconds after the failure started
- **THEN** the text is `Changed nearby: build-box went offline, reported just after`

#### Scenario: Many routes

- **WHEN** a router stopped serving 5 routes 1 minute before the failure
- **THEN** the text names 3 of them and says `and 2 more`

#### Scenario: Noticed after a reconnect

- **WHEN** the nearby change has `gap: true` and was recorded before the failure started
- **THEN** the text ends in `before or earlier`
