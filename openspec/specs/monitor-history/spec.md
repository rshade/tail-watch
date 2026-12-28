# monitor-history Specification

## Purpose

Define the short window of check runs and stats readings tail-watch keeps so the monitor
UI can show what changed recently, the bounds on it, and the guarantee that it never
affects alerting.

## Requirements

### Requirement: History window

While the monitor UI is on, tail-watch SHALL keep the check runs and stats readings of the
last 30 minutes for every monitor, including one learned or created while it runs. With
the UI off, or with `--once`, it SHALL keep none.

#### Scenario: Older than the window

- **WHEN** a check has run every 30 seconds for two hours
- **THEN** its history holds the runs of the last 30 minutes and no older run

#### Scenario: UI off

- **WHEN** the collector runs with the UI off
- **THEN** no run or reading is kept

### Requirement: History bounds

tail-watch SHALL keep at most 360 runs of one check and 120 readings of one monitor,
dropping the oldest first, so a short interval cannot grow memory without limit.

#### Scenario: Very short interval

- **WHEN** a check runs every second for 30 minutes
- **THEN** its history holds the newest 360 runs

### Requirement: What a run records

A run SHALL record when it finished and whether it passed, and its latency only when it
passed. The latest error of a check SHALL be the same text alerts use, so an error that is
withheld there is withheld here.

#### Scenario: Failed run

- **WHEN** a `tcp:445` check is refused
- **THEN** its newest run is a failure with no latency, and its error says the connection
  was refused

#### Scenario: Withheld error

- **WHEN** an `http:` check on a target with `http_headers` fails after the headers were
  sent
- **THEN** the history shows `response error withheld: target sends http_headers`

### Requirement: What a reading records

A reading SHALL record its time and the numeric Host and Tailscale figures of that round.
A source that failed, and a rate that is absent or waiting, SHALL be recorded as missing
and never as zero.

#### Scenario: Exporter restarts

- **WHEN** `node_exporter` is unreachable for two rounds and then returns
- **THEN** those two readings have no Host figures and the readings around them do

### Requirement: History never affects alerting

Recording history, or failing to, SHALL NOT change an alert state, send an event, or delay
or trigger a check. It MUST NOT be written to `collector.state_dir`, exported on
`/metrics`, or put in an event payload.

#### Scenario: Restart

- **WHEN** the collector restarts
- **THEN** history starts empty, and open incidents are restored as before

### Requirement: History follows the monitor

Deleting a monitor, or replacing it with an edit, SHALL discard its history.

#### Scenario: Edited address

- **WHEN** an editor changes the address of a UI monitor
- **THEN** its history holds only runs made after the edit
