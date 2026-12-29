# Spec Delta

## ADDED Requirements

### Requirement: Nearby change in custom details

A `trigger` for a `target.down` with a nearby change SHALL carry its text as
`custom_details.nearby_change`. The summary, severity and dedup key SHALL NOT depend on it.

#### Scenario: Trigger with a nearby change

- **WHEN** `nyc-nas` goes DOWN after `nyc-router` stopped serving `10.10.53.0/24`
- **THEN** `custom_details.nearby_change` is
  `Changed nearby: nyc-router stopped serving 10.10.53.0/24, 7s before`, and the dedup key is
  the one the alert would have without it
