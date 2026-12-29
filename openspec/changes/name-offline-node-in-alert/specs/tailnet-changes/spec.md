# Spec Delta

## MODIFIED Requirements

### Requirement: Nearby change

The nearby change of a failure SHALL be the one closest to its start among the changes around
the monitor that were recorded at or before the start and at most 15 minutes before it, and
the late offline reports. A late offline report is an `offline` change recorded at most 2
minutes after the start, for a node that has not come back online since. On a tie the earlier
change SHALL win. A nearby change SHALL never be described as the cause.

#### Scenario: Two changes before a failure

- **WHEN** `nyc-nas` starts failing, its router dropped a route 7 seconds earlier, and its
  router's tags changed 10 minutes earlier
- **THEN** the nearby change is the dropped route

#### Scenario: Nothing recent

- **WHEN** the last change around the monitor was 20 minutes before it started failing
- **THEN** the failure has no nearby change

#### Scenario: Node reported offline late

- **WHEN** `build-box` starts failing, and its node is reported offline 14 seconds later
- **THEN** the nearby change is `build-box` going offline

#### Scenario: Router reported offline late

- **WHEN** `nyc-nas` starts failing, and the node of its router `nyc-router` is reported
  offline 14 seconds later
- **THEN** the nearby change is `nyc-router` going offline

#### Scenario: Closer change before the failure

- **WHEN** a router dropped a route 7 seconds before the failure and is reported offline 14
  seconds after it started
- **THEN** the nearby change is the dropped route

#### Scenario: Older change before the failure

- **WHEN** a node's tags changed 10 minutes before the failure and the node is reported
  offline 14 seconds after it started
- **THEN** the nearby change is the node going offline

#### Scenario: Node already back

- **WHEN** a node is reported offline 14 seconds after the failure started and online again 5
  seconds later
- **THEN** a lookup after that does not use the offline report

#### Scenario: Other late changes

- **WHEN** a router stops serving a route 5 seconds after the failure started
- **THEN** that is not the nearby change

#### Scenario: Reported after two minutes

- **WHEN** a node is reported offline 3 minutes after the failure started
- **THEN** that is not the nearby change
