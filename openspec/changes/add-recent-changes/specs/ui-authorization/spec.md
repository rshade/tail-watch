# Spec Delta

## MODIFIED Requirements

### Requirement: Roles and what they allow

When authorization is on, every `/api/v1` request except `GET /api/v1/me` SHALL need a
role taken from the configured capability. The role `viewer` SHALL allow `GET` on
`/targets`, `/targets/{name}/history`, `/targets/{name}/changes`, `/summary`, `/peers`,
`/routes`, `/sinks` and `/silences`. The role `editor` SHALL also allow `POST`, `PUT` and
`DELETE` on targets and routes, `POST` and `DELETE` on silences, and `POST` on `/validate`,
`/probe` and `/route-preview`.

#### Scenario: Viewer reads

- **WHEN** a caller with role `viewer` requests `GET /api/v1/targets`
- **THEN** the response is 200 with the monitor list

#### Scenario: Editor writes

- **WHEN** a caller with role `editor` sends a valid `POST /api/v1/targets`
- **THEN** the response is 201 and the monitor is created

#### Scenario: Viewer cannot silence

- **WHEN** a caller with role `viewer` sends a valid `POST /api/v1/silences`
- **THEN** the response is 403 and nothing is silenced

#### Scenario: Viewer lists silences

- **WHEN** a caller with role `viewer` requests `GET /api/v1/silences`
- **THEN** the response is 200

#### Scenario: Viewer reads a monitor's history

- **WHEN** a caller with role `viewer` requests `GET /api/v1/summary` and
  `GET /api/v1/targets/nyc-nas/history`
- **THEN** both responses are 200

#### Scenario: Viewer reads a monitor's changes

- **WHEN** a caller with role `viewer` requests `GET /api/v1/targets/nyc-nas/changes`
- **THEN** the response is 200
