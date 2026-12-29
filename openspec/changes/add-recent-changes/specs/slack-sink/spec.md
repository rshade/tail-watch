# Spec Delta

## ADDED Requirements

### Requirement: Nearby change in a down message

A `target.down` with a nearby change SHALL show its text on a line of its own after the
error, in the blocks and in the `text` fallback, escaped like other event text.

#### Scenario: Down message with a nearby change

- **WHEN** `nyc-nas` goes DOWN after `nyc-router` stopped serving `10.10.53.0/24`
- **THEN** the message has the line
  `Changed nearby: nyc-router stopped serving 10.10.53.0/24, 7s before`

#### Scenario: Message without one

- **WHEN** a down event has no nearby change
- **THEN** the message is the same as before this capability existed
