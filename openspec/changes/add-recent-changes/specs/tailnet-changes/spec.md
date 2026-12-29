# Spec Delta

## Purpose

Define what tail-watch remembers about changes on the tailnet around each monitor, so an
alert and the monitor page can say what happened near a failure, and what it never stores.

## ADDED Requirements

### Requirement: When changes are recorded

tail-watch SHALL record tailnet changes whenever `collector.state_dir` is set, with the
monitor UI on or off. It SHALL record none without `state_dir`, with
`collector.local_only`, or with `--once`.

#### Scenario: UI off

- **WHEN** the collector runs with `state_dir` set and the UI off, and the node of a monitor
  goes offline
- **THEN** the change is recorded

#### Scenario: No state directory

- **WHEN** the collector runs without `state_dir`
- **THEN** nothing is recorded, no error is logged, and alerts are sent without a nearby
  change

### Requirement: Kinds of change

A change SHALL be one of: the node `joined`, `left`, came `online`, went `offline`, changed
the `routes` it serves, its `tags` or its `key` expiry, or the monitor moved to another
`router`. A value that was unknown and becomes known SHALL NOT be a change, and neither
SHALL a list whose order alone differs.

#### Scenario: Router drops a route

- **WHEN** the node of `nyc-router` stops serving `10.10.53.0/24`
- **THEN** a `routes` change with `10.10.53.0/24` removed is recorded for `nyc-router`

#### Scenario: Online state becomes known

- **WHEN** tail-watch first learns that a node it already knew is online
- **THEN** nothing is recorded

### Requirement: Only monitored nodes are recorded

A change SHALL be recorded for every monitor whose address is that node's Tailscale IP or
its DNS name, and for no other node. A short name SHALL match only a node in the collector's
own tailnet. A name the node chose for itself SHALL NOT be used to match, and a target on
`network: local` SHALL never match.

#### Scenario: Node without a monitor

- **WHEN** a phone that no monitor points at goes offline
- **THEN** nothing is recorded

#### Scenario: Shared node with the same short name

- **WHEN** a monitor's address is `nas` and `nas.other.ts.net`, shared in from another
  tailnet, goes offline
- **THEN** nothing is recorded for that monitor

#### Scenario: Two monitors on one node

- **WHEN** `proxmox` and `proxmox-ui` point at one node and it goes offline
- **THEN** the change is recorded for both

### Requirement: Router moves

A monitor SHALL get a `router` change when the subnet router learned for it is replaced or
lost. Learning a first router, and adding, editing or deleting a monitor, SHALL NOT be a
router change for any monitor.

#### Scenario: Move to a standby

- **WHEN** `nyc-nas` was behind `nyc-router` and is learned to be behind `nyc-b`
- **THEN** a `router` change from `nyc-router` to `nyc-b` is recorded for `nyc-nas`

#### Scenario: Editing the router's monitor

- **WHEN** an editor saves a change to the monitor that covers the router of `nyc-nas`
- **THEN** no change is recorded for `nyc-nas`

### Requirement: Changes across a disconnect

Losing the connection to tailscaled, or tailscaled leaving the `Running` state, SHALL NOT
itself be recorded as nodes leaving, joining or moving. Once tailscaled is running again,
tail-watch SHALL compare the tailnet with what it last saw and record what differs with
`gap: true`, because the time is only when it was noticed. The first view after a start
SHALL record nothing.

#### Scenario: Collector's tailscaled restarts

- **WHEN** the collector's tailscaled restarts and no other node changed
- **THEN** nothing is recorded, and later changes are recorded as usual

#### Scenario: Route dropped meanwhile

- **WHEN** a monitored router drops a route while the collector is disconnected
- **THEN** the change is recorded after the reconnect with `gap: true`

#### Scenario: Collector starts

- **WHEN** the collector starts on a tailnet with 30 nodes
- **THEN** no node is recorded as joined

### Requirement: What a change holds

A recorded change SHALL hold only `at`, `node`, `kind`, `added`, `removed`, `expires`, `expired`,
`from`, `to` and `gap`. tail-watch MUST NOT record node or machine keys, auth keys, node IP
addresses, users, OS or client versions, check errors, response bodies, headers or sink
URLs.

#### Scenario: Node without a name

- **WHEN** a monitored node has neither a DNS name nor a hostname
- **THEN** its change is recorded as `unnamed node`, without its key

#### Scenario: Name with control characters

- **WHEN** a node's name holds a newline
- **THEN** its change is one entry, and the entries around it can still be read

### Requirement: Where changes are kept

Changes SHALL be kept in `<state_dir>/monitors/<monitor>/changes.jsonl`, one JSON object a
line. At 256 KiB the file SHALL be renamed to `changes.jsonl.1`, replacing the previous one.
Folders SHALL have mode 0700 and files 0600. tail-watch SHALL NOT follow a symbolic link
there, and a monitor name that cannot be a folder name SHALL record nothing.

#### Scenario: Busy monitor

- **WHEN** a node goes on and offline thousands of times
- **THEN** its monitor's folder holds at most two files of about 256 KiB each

#### Scenario: Monitor named with two dots

- **WHEN** a monitor is named `..`
- **THEN** nothing is written for it, and nothing is written outside `monitors/`

#### Scenario: Line cut short

- **WHEN** a crash leaves half a line at the end of the file
- **THEN** that line is skipped and the others are read

### Requirement: How long changes are kept

tail-watch SHALL drop changes older than 30 days, at startup and once a day.

#### Scenario: Quiet node

- **WHEN** a monitor's only change is 31 days old and the collector starts
- **THEN** that change is gone from disk

### Requirement: Changes never affect alerting

Recording or reading changes, or failing to, SHALL NOT change an alert state, delay or
trigger a check, or prevent or hold back a notification. A failure SHALL be logged once a
day at most, without the contents of a change.

#### Scenario: Full disk

- **WHEN** the disk under `state_dir` is full and a monitored node goes offline
- **THEN** one warning is logged, and the monitor's alert is sent as usual

### Requirement: Changes around a monitor

The changes around a monitor SHALL be its own and those of the subnet router it is behind,
or was behind in the last 24 hours, each listed once.

#### Scenario: Route already lost

- **WHEN** `nyc-router` dropped the route to `nyc-nas`, and `nyc-nas` no longer has a router
- **THEN** the changes around `nyc-nas` still include the route `nyc-router` dropped

### Requirement: Nearby change

The nearby change of a failure SHALL be the change around the monitor that is closest to the
start of the failure, among those recorded no later than its start and at most 15 minutes
before it. It SHALL be described as happening before the failure and never as its cause.

#### Scenario: Two changes before a failure

- **WHEN** `nyc-nas` starts failing, its router dropped a route 7 seconds earlier, and its
  router's tags changed 10 minutes earlier
- **THEN** the nearby change is the dropped route

#### Scenario: Nothing recent

- **WHEN** the last change around the monitor was 20 minutes before it started failing
- **THEN** the failure has no nearby change
