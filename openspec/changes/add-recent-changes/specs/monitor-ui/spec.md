# Spec Delta

## ADDED Requirements

### Requirement: Recent changes on the monitor page

The monitor page SHALL end with a `Recent changes` section, below the checks and the
figures, listing the changes around the monitor newest first: when, the monitor it was
recorded for, linked to its page, with the node's name when that differs, and what changed.
The section SHALL be absent when there are none, and SHALL say a change is not necessarily
the reason for a failure.

#### Scenario: Router dropped a route

- **WHEN** a viewer opens `nyc-nas` after its router stopped serving `10.10.53.0/24`
- **THEN** the last section has a row with a link to `nyc-router` and
  `stopped serving 10.10.53.0/24`

#### Scenario: Quiet monitor

- **WHEN** nothing changed around a monitor in the last 24 hours
- **THEN** the page has no `Recent changes` heading

#### Scenario: Name chosen by a node

- **WHEN** a node's name holds HTML
- **THEN** the page shows it as text

### Requirement: Changes near a failure

While a monitor is `DOWN`, a change from 15 minutes before to 2 minutes after the failure
started SHALL show its time relative to the failure, because Tailscale can report a change
late. Only the closest one SHALL be highlighted. Other changes SHALL show their age.

#### Scenario: Before and after

- **WHEN** a node is reported offline 14 seconds after its monitor went down
- **THEN** the row says `14s after it went down` and is the highlighted one

#### Scenario: Monitor is up

- **WHEN** the monitor is `UP`
- **THEN** every row shows its age and none is highlighted

### Requirement: Older changes

The section SHALL show the newest 10 changes, with a button that shows the older ones the
collector returned.

#### Scenario: Nineteen changes

- **WHEN** the collector returns 19 changes
- **THEN** 10 are shown with a `Show 9 older` button, and pressing it shows all 19 until the
  viewer leaves the page
