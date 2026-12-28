# Stats

Current readings for a YAML target that lists `stats`. Setup is in
[Show machine and Tailscale stats](../how-to/target-stats.md). The config key
is in [Configuration](config.md).

tail-watch reads only the sources a target lists. It does not discover
exporters, try other ports, or install anything. A reading, a missing figure,
or a failed read does not change alert state, open or close an incident, send
an event, or run a check.

Readings are kept in memory: the last two scrapes of each source, and the
numeric figures of the last 30 minutes, at most 120 readings per target.
They are not written to `collector.state_dir`, not exported on `/metrics`,
and not put in an event. A restart shows nothing from before it, and rates
appear on the second reading.

## Sources

| Source | Request | Address |
| --- | --- | --- |
| `node_exporter` | `GET http://<addr>:<port>/metrics` | The target's `addr`. Port `9100`, or `node_exporter:<port>`. |
| `tailscale` | `GET http://<ip>:5252/metrics` | The target's Tailscale IP. A DNS or MagicDNS name is resolved first. The request host is that IP and port, because tailscaled redirects any other host. |

Both dial through the same path as a `tcp:` check on that target. Proxy
environment variables are not used, and redirects are not followed.

`tailscale` is rejected on `network: local` and on a literal non-Tailscale
IP (`tailscale stats require the node's Tailscale address`). A name is
allowed; if it resolves to a non-Tailscale address the source reports
`not_tailscale` and nothing is dialed. Any `stats` entry is rejected when
`collector.local_only` is set (`stats is not valid in local-only mode`).

Listing the same kind twice is a config error, including
`node_exporter` and `node_exporter:9101` together. An unknown kind names
`targets[i].stats[j]` and the accepted sources `node_exporter` and
`tailscale`.

## Schedule and limits

| Limit | Value |
| --- | --- |
| Interval | 15 seconds, first round at startup |
| Read timeout | 5 seconds |
| Concurrent reads | 8 |
| Response | 8 MiB, 100,000 lines, or 64 labels on one line, then `too_large` |
| Redirects | Not followed. A `302` is `http_status` with detail `HTTP 302`. |
| Node lookup | One LocalAPI `Status` per round, after the exporter reads |

`GET /api/v1/stats` returns an object keyed by target name. Each value has
`at` (RFC 3339), and `node`, `host` and `tailscale` when that part exists.
An empty object means nothing has been stored. The field is omitted from
`GET /api/v1/targets` when the target lists no sources; otherwise `stats` is
the configured text, such as `node_exporter:9101`. A viewer can read the
endpoint. The UI must be on; otherwise the path is `404`.
`GET /api/v1/targets/{name}/history` returns the figures of the last 30
minutes. See [HTTP endpoints](cli.md#http-endpoints).

A rate key whose value is JSON `null` is waiting: the counter is known, and
there are not yet two readings, or a matching counter decreased (a reset).
A key that is absent means the exporter did not offer that metric. Zero is
a real reading, including a counter that did not increase.

## Host figures

From `node_exporter`. A figure whose metrics are missing is absent.

| Field | Meaning |
| --- | --- |
| `cpu_percent` | Share of `node_cpu_seconds_total` that is not `idle` or `iowait`. A rate. |
| `mem_percent` | `(MemTotal - MemAvailable) / MemTotal`, from `node_memory_MemTotal_bytes` and `node_memory_MemAvailable_bytes`. |
| `disk_percent` | `(size - avail) / size` for a filesystem mounted at `/`. `node_filesystem_size_bytes` and `node_filesystem_avail_bytes`. When more than one remains, a `rootfs` device or fstype is dropped, and the largest size is used. |
| `uptime_secs` | `node_time_seconds - node_boot_time_seconds`, or the reading time minus boot when node time is absent. |
| `net_in_bps` | Receive bits per second from `node_network_receive_bytes_total`. |
| `net_out_bps` | Transmit bits per second from `node_network_transmit_bytes_total`. |
| `ip_forwarding` | `true` when `node_netstat_Ip_Forwarding` is `1`, otherwise `false`. |
| `conntrack_percent` | `node_nf_conntrack_entries / node_nf_conntrack_entries_limit`. Absent when the limit is missing or not positive. `--no-collector.conntrack` leaves this figure out and keeps the others. |

`net_in_bps` and `net_out_bps` leave out device `lo` and devices whose names
start with `tailscale`, `docker`, `veth` or `br-`, so a subnet router does
not count the same traffic on `tailscale0` and `eth0`. If every device is
left out, the rate is `0`. A decrease of any series of that metric, including
a skipped device, makes the rate absent for that interval.

## Tailscale figures

From the node's client metrics. Drops count one reason each, so ordinary
multicast drops are not shown as faults.

| Field | Meaning |
| --- | --- |
| `in_bps` | Bits per second from `tailscaled_inbound_bytes_total`. |
| `out_bps` | Bits per second from `tailscaled_outbound_bytes_total`. |
| `path_percent` | Share of those byte increases by `path` label: `direct` (`direct_ipv4` and `direct_ipv6`), `derp`, and `peer_relay` (`peer_relay_ipv4` and `peer_relay_ipv6`). Other path labels are left out of the groups. A total of zero yields `0` for each. If one of the two byte metrics is missing, the other is used. If either is waiting or decreased, the whole object is that kind. |
| `acl_drops_per_sec` | Inbound `tailscaled_inbound_dropped_packets_total` with `reason="acl"`, per second. |
| `send_errors_per_sec` | Outbound `tailscaled_outbound_dropped_packets_total` with `reason="error"`, per second. Reason `multicast` does not count and does not blank the rate. |
| `advertised_routes` | `tailscaled_advertised_routes`. |
| `approved_routes` | `tailscaled_approved_routes`. |
| `health_warnings` | `tailscaled_health_messages` with `type="warning"`. The metric with no warning series is `0`. The metric missing entirely leaves the field out. |

A decrease of any series of a byte metric blanks `path_percent` for that
interval, including a path label that is not in the three groups. A series
that is new in the later reading is left out of that interval.

## Node figures

From one LocalAPI `Status` per round, for a target whose address is a
Tailscale IP of a peer, including this collector. A subnet route does not
match: `10.20.0.50` behind a router has no node figures, and the router's
are not shown in its place. A failed status, or no peer match, leaves `node`
out. Exporter reads still finish.

| Field | Meaning |
| --- | --- |
| `os` | The peer's OS. |
| `path` | Path from this collector. `idle` when the peer has no recent traffic from this collector. Otherwise `direct` when it has a current address, then `peer relay`, then `DERP <region>`. |
| `key_expiry` | Key expiry in UTC RFC 3339. Omitted when the peer has none. |
| `primary_routes` | Subnet routes this peer is primary for. An empty list when it is primary for none. |

## Failure reasons

A failed source reports one reason and none of its figures. The other source
on the same target is unchanged. The next successful read starts as a first
reading, so rates wait one interval.

| `error` | When |
| --- | --- |
| `timeout` | The read exceeded 5 seconds, including a grant that drops the packets. |
| `refused` | The connection was refused: `node_exporter` is not running on that port, or the web client is off until `tailscale set --webclient`. |
| `unreachable` | The dial failed for another reason. |
| `unresolved` | The name did not resolve. |
| `not_tailscale` | `tailscale` resolved to an address that is not a Tailscale IP. Nothing is dialed. |
| `http_status` | The response was not `200`. `detail` is `HTTP <code>`. The redirect target is not contacted. |
| `too_large` | The response is over a limit in the table above, or its `Content-Length` is over 8 MiB. |
| `not_metrics` | The body is not Prometheus text, or it has no `node_` series (`node_exporter`) or no `tailscaled_` series (`tailscale`). |

The UI shows one emphasized sentence. `timeout` includes the grant hint.
`refused` names `node_exporter` for Host, and `tailscale set --webclient` for
Tailscale. `http_status` prefixes the
detail, for example `Host unavailable: HTTP 302. The exporter returned an
HTTP error.`

tail-watch logs `stats source unavailable` (warn) when a source starts
failing or the reason string changes, and `stats source recovered` (info)
when it is read again. A repeat of the same reason is not logged, and a
change of `detail` alone is not a new reason. Both lines carry `target` and
`source`. The first success does not log recovered. With the UI off and at
least one target listing `stats`, startup logs one warning and reads
nothing: `stats are configured but the UI is off; not reading them`.

## How the UI shows a figure

The monitor list has a **Stats** column. It shows CPU, memory and disk for a
target with Host figures, traffic for one with Tailscale figures, and says so
when a source could not be read. When another figure is emphasized, the most
severe one is named, with a count of the rest.

The monitor's page lists every figure under Node, Host and Tailscale. An
absent figure is left out, and so are the subnet routes of a node that
advertises none. A waiting rate renders as `…`. A figure that is a single
rate, percent or count also shows its highest value and a trend over the last
30 minutes, with a gap where a reading is missing.

An emphasized figure moves to **Needs attention**, most severe first. A
percent at or above 90 is marked down, and at or above 75 is marked quiet; the
number is always in the text. These are also emphasized: ACL drops and send
errors above zero, health warnings above zero, IP forwarding off while the
node has a primary route, unapproved routes (`advertised_routes` greater than
`approved_routes`), and a key expiry within 14 days, including one already
past. Text from a reading is inserted as text, not as HTML.
