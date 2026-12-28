# collector-config Delta

## ADDED Requirements

### Requirement: Target stats sources

A target SHALL accept `stats`, a list of `node_exporter`, `node_exporter:<port>` or
`tailscale`. An unknown source, an invalid port, a port on `tailscale`, and a source
listed twice SHALL each be a config error that names `targets[i].stats[j]`. Omitting
`stats` and an empty list both mean no stats.

#### Scenario: Both sources

- **WHEN** a target has `stats: [node_exporter, tailscale]`
- **THEN** the config loads

#### Scenario: Unknown source

- **WHEN** a target has `stats: [windows_exporter]`
- **THEN** loading fails with an error naming `targets[0].stats[0]` and the accepted
  sources

#### Scenario: Same source twice

- **WHEN** a target has `stats: [node_exporter, "node_exporter:9101"]`
- **THEN** loading fails with a duplicate source error

### Requirement: Stats source placement

The `tailscale` source SHALL be rejected on a target with `network: local` and on a
target whose `addr` is a literal non-Tailscale IP, because tailscaled serves metrics only
on the node's own Tailscale address. Any `stats` entry SHALL be rejected with
`collector.local_only: true`, which has no UI to show it.

#### Scenario: Tailscale stats on a LAN address

- **WHEN** a target with `addr: 10.20.0.50` has `stats: [tailscale]`
- **THEN** loading fails and the error says to use the node's Tailscale address

#### Scenario: Node exporter on a local target

- **WHEN** a target with `network: local` has `stats: [node_exporter]`
- **THEN** the config loads

#### Scenario: Local-only collector

- **WHEN** `collector.local_only: true` and a target has `stats: [node_exporter]`
- **THEN** loading fails with `stats is not valid in local-only mode`
