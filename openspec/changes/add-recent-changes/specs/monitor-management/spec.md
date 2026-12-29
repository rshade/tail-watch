# Spec Delta

## ADDED Requirements

### Requirement: Changes endpoint

`GET /api/v1/targets/{name}/changes` SHALL return the collector's time as `now`,
`down_since` while the monitor is `DOWN`, and `changes`: the changes around the monitor in
the last 24 hours, newest first and at most 50, each with the fields it was recorded with
and `monitor`. It SHALL need the `viewer` role when authorization is on. An unknown name
SHALL return 404.

#### Scenario: Viewer reads changes

- **WHEN** a `viewer` requests the changes of `nyc-nas`, whose router dropped a route
- **THEN** the response is 200 and its first change has `"monitor": "nyc-router"` and
  `"kind": "routes"`

#### Scenario: No changes

- **WHEN** nothing changed around the monitor, or changes are not recorded
- **THEN** the response is 200 with `"changes": []`

#### Scenario: Unknown monitor

- **WHEN** no monitor is named `gone`
- **THEN** `GET /api/v1/targets/gone/changes` returns 404 with a JSON error

#### Scenario: No role

- **WHEN** authorization is on and the caller has no role
- **THEN** the response is 403 and holds no change

### Requirement: Repeated changes do not hide others

The changes endpoint SHALL return at most the newest 4 `online` and `offline` changes of a
node together, and the newest 10 of each other kind of a node. While the monitor is `DOWN`,
the last change before the failure and the first one after it SHALL always be returned.

#### Scenario: Flapping router

- **WHEN** a router went on and offline 40 times after `nyc-nas` moved behind it
- **THEN** the changes of `nyc-nas` still include the move

#### Scenario: Flapping after a failure

- **WHEN** a node goes offline, its monitor goes down, and the node then flaps 100 times
- **THEN** the offline change just before the failure is still returned

### Requirement: Changes follow the monitor

Deleting a monitor SHALL delete its recorded changes, and a change noticed before the delete
SHALL NOT bring them back. Editing a monitor SHALL keep them. A learned router that is
dropped SHALL keep its changes until they expire, because that is when they matter.

#### Scenario: Delete

- **WHEN** an editor deletes `lab-nas`
- **THEN** `<state_dir>/monitors/lab-nas` is gone

#### Scenario: Edit

- **WHEN** an editor changes the interval of `lab-nas`
- **THEN** its earlier changes are still listed
