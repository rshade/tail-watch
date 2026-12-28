# target-stats Specification

## Purpose

Define the current machine and Tailscale figures tail-watch shows beside a monitor: which
exporters they come from, what each figure means, the limits on reading them, and the
guarantee that they never affect alerting.

## Requirements

### Requirement: Stats are opt-in per target

tail-watch SHALL read an exporter only for a target whose `stats` list names it. It MUST
NOT discover exporters, try ports that are not listed, or install or configure anything
on a target.

#### Scenario: Target without stats

- **WHEN** a target has no `stats` key
- **THEN** no request is made to ports 9100 or 5252 of that target

#### Scenario: Only the listed source is read

- **WHEN** a target has `stats: [node_exporter]`
- **THEN** port 9100 is read and port 5252 is not

### Requirement: Stats never affect alerting

A reading, or a failure to read, SHALL NOT change a target's alert state, open, escalate
or close an incident, send an event, or delay or trigger a check.

#### Scenario: Exporter stops while the target is up

- **WHEN** a target is `UP` and its `node_exporter` stops
- **THEN** the target stays `UP`, no event is sent, and its stats show the read failure

#### Scenario: Alarming figure

- **WHEN** a target's root filesystem is 99% used
- **THEN** no event is sent

### Requirement: Stats run only with the UI

tail-watch SHALL read stats only while the monitor UI is on, because nothing else shows
them. With the UI off and at least one target with `stats`, it SHALL log one warning at
startup and read nothing. `--once` SHALL NOT read stats.

#### Scenario: UI off

- **WHEN** a target has `stats` and the UI is off
- **THEN** the log has one `stats are configured but the UI is off; not reading them`
  warning and no exporter is contacted

#### Scenario: One-shot run

- **WHEN** tail-watch runs with `--once` on a config that has `stats`
- **THEN** no exporter is contacted

### Requirement: Node exporter source

The `node_exporter` source SHALL be read with `GET http://<addr>:<port>/metrics`, where
`<addr>` is the target's `addr` and `<port>` defaults to `9100`. The connection SHALL be
made through `netEnv`, on the same path a `tcp:` check on that target uses.

#### Scenario: Device behind a subnet router

- **WHEN** target `nyc-nas` at `10.20.0.50` has `stats: [node_exporter]`
- **THEN** `10.20.0.50:9100` is read over the accepted subnet route

#### Scenario: Custom port

- **WHEN** a target has `stats: ["node_exporter:9101"]`
- **THEN** port 9101 is read

### Requirement: Tailscale source

The `tailscale` source SHALL be read with `GET http://<ip>:5252/metrics`, where `<ip>` is
the target's Tailscale address. A DNS or MagicDNS name SHALL be resolved to that address
first, because tailscaled redirects a request whose host is not its Tailscale IP. A name
that resolves to a non-Tailscale address SHALL be reported as `not_tailscale`.

#### Scenario: MagicDNS name

- **WHEN** a target's `addr` is the short name `nyc-router`
- **THEN** the request goes to that peer's `100.x.y.z:5252` with the address as its host

#### Scenario: Web interface is off

- **WHEN** `tailscale set --webclient` was never run on the node
- **THEN** the source reports `refused` and the other sources of the target still show

### Requirement: Read schedule and limits

Each source SHALL be read every 15 seconds, starting at startup. A read SHALL be cancelled
after 5 seconds, not counting up to 5 seconds to resolve the target's name first, and at
most 8 reads SHALL run at once. A response over 8 MiB, 100,000 lines or 64 labels on one
line SHALL be refused as `too_large`. Redirects SHALL NOT be followed and proxy environment variables
SHALL NOT be used.

#### Scenario: Slow exporter

- **WHEN** one exporter accepts the connection and never answers
- **THEN** its source reports `timeout` after 5 seconds and the other targets' figures
  still update

#### Scenario: Small response that is costly to parse

- **WHEN** an exporter answers with one line of 8000 labels
- **THEN** the source reports `too_large` and the response is not parsed

#### Scenario: Redirect

- **WHEN** an exporter answers `302`
- **THEN** the source reports `http_status` with detail `HTTP 302` and the redirect target
  is not contacted

### Requirement: Readings are held in memory only

tail-watch SHALL keep the latest two readings of each source, and the figures computed
from earlier ones only as the monitor-history capability allows, in memory. Readings
MUST NOT be written to `collector.state_dir`, exported on `/metrics`, or put in an event
payload.

#### Scenario: Restart

- **WHEN** the collector restarts
- **THEN** no figure from before the restart is shown, and rates appear after the second
  reading

### Requirement: Rates from counters

A rate SHALL be the increase of the matching counters between the last two readings,
divided by the seconds between them. A rate SHALL be absent, not zero, until there are two
readings, and for the interval in which any matching counter decreased. A series that is
new in the later reading SHALL be left out of that interval.

#### Scenario: First reading

- **WHEN** a source has been read once
- **THEN** its rates and `cpu_percent` are absent and its gauges are present

#### Scenario: Counter reset

- **WHEN** a node restarts and its counters start again from zero
- **THEN** its rates are absent for one interval and correct after the next reading

#### Scenario: Every counter replaced

- **WHEN** the earlier reading has only `eth0` and the later one only `eth1`
- **THEN** `net_in_bps` is absent for that interval, not zero

### Requirement: Host figures

From `node_exporter`, tail-watch SHALL report `cpu_percent` (time not `idle` or `iowait`),
`mem_percent` (from `MemAvailable`), `disk_percent` of the filesystem mounted at `/`,
`uptime_secs`, `net_in_bps` and `net_out_bps`, `ip_forwarding` and `conntrack_percent`. A
figure whose metrics are missing, `NaN` or infinite SHALL be absent.

#### Scenario: Collector disabled on the host

- **WHEN** `node_exporter` runs with `--no-collector.conntrack`
- **THEN** `conntrack_percent` is absent and the other host figures are present

#### Scenario: Network rate counts physical traffic once

- **WHEN** a subnet router forwards traffic from `tailscale0` to `eth0`
- **THEN** `net_in_bps` and `net_out_bps` leave out loopback, `tailscale*`, `docker*`,
  `veth*` and `br-*` devices

### Requirement: Tailscale figures

From tailscaled, tail-watch SHALL report `in_bps`, `out_bps`, `path_percent` (`direct`,
`derp`, `peer_relay`), `acl_drops_per_sec`, `send_errors_per_sec`, `advertised_routes`,
`approved_routes` and `health_warnings`. Drops SHALL count only reason `acl` inbound and
reason `error` outbound, so routine multicast drops are not reported.

#### Scenario: Policy blocks a port

- **WHEN** a client keeps sending packets that the tailnet policy denies at the node
- **THEN** `acl_drops_per_sec` is greater than 0

#### Scenario: Multicast only

- **WHEN** the only drops are outbound with reason `multicast`
- **THEN** `send_errors_per_sec` is 0

#### Scenario: Unapproved route

- **WHEN** a router advertises 3 routes and 2 are approved
- **THEN** `advertised_routes` is 3 and `approved_routes` is 2

### Requirement: Node figures

For a target whose address belongs to a tailnet peer, tail-watch SHALL report `os`,
`path`, `key_expiry` and `primary_routes` from one LocalAPI `Status()` per round. `path` is
`direct`, `peer relay`, `DERP <region>` or `idle`, as seen from the collector. A target
that is not a peer SHALL have no node figures.

#### Scenario: Device behind a subnet router

- **WHEN** the target is `10.20.0.50` behind `nyc-router`
- **THEN** it has no node figures, and the router's are not shown in their place

#### Scenario: Idle peer

- **WHEN** a peer has a home DERP region and no recent traffic from the collector
- **THEN** its `path` is `idle`, not that region

#### Scenario: Status fails

- **WHEN** the LocalAPI does not answer
- **THEN** node figures are absent and exporter figures are still read

### Requirement: Read failure reasons

A source that cannot be read SHALL report one of `timeout`, `refused`, `unreachable`,
`unresolved`, `not_tailscale`, `http_status`, `too_large` or `not_metrics`, and none of its
figures. `not_metrics` covers a body that does not parse and one with no `node_` or
`tailscaled_` series for its source.

#### Scenario: Policy drops the packets

- **WHEN** the tailnet policy does not allow the collector to reach port 9100
- **THEN** the source reports `timeout`

#### Scenario: Body that crashes the parser

- **WHEN** an exporter's response makes the metrics parser panic
- **THEN** the source reports `not_metrics` and the collector keeps running

#### Scenario: Another exporter on the port

- **WHEN** `windows_exporter` answers on the configured port
- **THEN** the source reports `not_metrics`

### Requirement: Read failure logging

tail-watch SHALL log `stats source unavailable` when a source starts failing or fails for
a different reason, and `stats source recovered` when it is read again. It SHALL NOT log a
repeat of the same failure. Both lines carry `target` and `source`.

#### Scenario: Exporter down for an hour

- **WHEN** an exporter refuses connections for an hour and then returns
- **THEN** the log has one `stats source unavailable` and one `stats source recovered`
