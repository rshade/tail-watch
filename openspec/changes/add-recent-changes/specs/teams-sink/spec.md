# Spec Delta

## ADDED Requirements

### Requirement: Nearby change on a down card

A `target.down` card with a nearby change SHALL show its text as a detail line after the
error, with the characters listed in "Untrusted text" escaped.

#### Scenario: Card with a nearby change

- **WHEN** `nyc-nas` goes DOWN after `nyc-router` stopped serving `10.10.53.0/24`
- **THEN** the rendered card shows
  `Changed nearby: nyc-router stopped serving 10.10.53.0/24, 7s before` on its own line

#### Scenario: Tag that looks like markdown

- **WHEN** the change names a tag holding `_` characters
- **THEN** they show as typed and do not format the card
