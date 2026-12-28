# Design

## Context

A throwaway spike ran on the lab tailnet on 2026-12-22 (Docker nodes from
`scripts/live-stack.sh`). It read `node_exporter` and tailscaled's `:5252/metrics` on
several nodes, and its figures matched counters read inside each container. It also found
the problems that D3, D5 and D6 answer.

## Goals / Non-Goals

**Goals:** show what a machine and its tailscaled are doing now, from exporters that
already run; explain a failed read well enough to fix it; keep alerting untouched.

**Non-Goals:** the list in the proposal.

## What each source requires

| | `node_exporter` | `tailscale` |
| --- | --- | --- |
| On the target | `node_exporter` 1.x, Linux for every figure | tailscaled 1.78.0 or later, and `tailscale set --webclient` |
| Port | 9100, or the one configured | 5252, fixed by tailscaled |
| Tailnet policy | `tag:monitor` to the target on `tcp:9100` | `tag:monitor` to the node on `tcp:5252` |
| LAN device behind a router | Works, with a grant to the subnet on that port | No. It is not a Tailscale node |
| What else it exposes | Host metrics to anyone who can reach the port | The node's read-only web interface to anyone who can reach the port |

## Decisions

### D1. Read exporters directly, not a Prometheus server

Direct reads work with no Prometheus and reach LAN devices over routes the collector
already uses. Querying Prometheus would add history, but needs a server and a mapping from
`instance` labels to targets. The `statsSource` type has a kind, so it can be added later.

### D2. A separate loop, not a check kind

A check has pass or fail semantics, and the alerter acts on it. `statsReader` holds no
reference to the prober, alerter or notifier, so "stats never affect alerting" is true by
construction and not by a rule someone must remember.

### D3. `tailscale` resolves the name and dials the address

The web client answers `/metrics` only when the `Host` header is the node's own Tailscale
IP and port 5252, and otherwise redirects (`requireTailscaleIP` in
`client/web/web.go`). The source uses `tsResolver`, as `tsping` does. For the same reason
it takes no port.

### D4. Figures are fixed

A short, named set can be documented, tested and laid out. Arbitrary metric names would
make this a Grafana with no history. Each figure is defined in `docs/reference/stats.md`.

### D5. Rates are per series, and absent when unknown

Summing counters before subtracting hides a reset when another series grew. The increase
is taken per series; one decrease makes the rate absent for that interval. Absent is not
zero: a zero would claim the machine was idle.

### D6. Drops are split by reason

tailscaled counts outbound multicast as dropped, which is normal. Showing the total made a
healthy node look faulty in the spike. Inbound `acl` is the useful one: it rises when the
tailnet policy blocks a client, which is otherwise hard to see from the router.

### D7. Prometheus text parser

`github.com/prometheus/common/expfmt` parses the format. `CONTEXT.md` asks for a written
reason for a dependency that is not Tailscale-owned: Tailscale has no parser for this
format, the package is already linked into the binary by `promhttp`, and a hand-written one
would have to handle escaping and types. `go.mod` marks it direct; no version changes.

### D8. The page updates stats without rebuilding monitor rows

Figures change every 15 seconds. Rebuilding the table each time would drop keyboard focus
and close rows. Monitor rows are rebuilt only when monitors change, as today, and stats
cells are updated in place.

## CONTEXT.md boundaries

- **Not an NMS: changed.** The boundary said no interface counters. It becomes: current
  readings from exporters the operator already runs are shown beside a monitor; no
  history, no graphs, no alerts on them, no agent, no SNMP polling.
- **No changes to tailscaled:** kept. The operator turns the web client on.
- **No credentials:** kept. Neither source uses one. An exporter behind basic auth
  reports `http_status`.
- **No shared state:** kept. Readings are per collector and in memory.
- **Dependencies:** see D7.

## Risks / Trade-offs

- **Port 5252 also serves the read-only web interface.** Anyone the policy lets reach it
  can see it. The how-to says so and grants it to `tag:monitor` only.
- **An editor or viewer sees host figures.** They are less sensitive than the monitor list,
  and gated by the same role.
- **Exporter output is untrusted.** Size, time and redirects are bounded, and the page
  inserts text only.
- **Two targets on one host read it twice.** The cost is one small request per 15 seconds.
- **Traffic per peer is not available.** tailscaled's counters cover all peers together, so
  a router's figures cannot be split by client or by route.

## Migration Plan

None. A config without `stats` behaves as before. An older binary rejects a config that has
`stats` as an unknown key, so remove it before rolling back.

## Open Questions

None.

## Lab verification

`scripts/live-stack.sh up` and `collector` ran on the lab tailnet on 2026-12-22.
The collector was untagged, which is the script's default.

`nyc-router` lists both sources on the router's Tailscale address. Its reading had
host figures (CPU, memory, forwarding, conntrack, throughput, uptime), tailscaled
figures (path percents, ACL drops, send errors, advertised and approved routes,
health warnings) and node figures (Linux, a direct path, key expiry, and primary
route `10.10.53.0/24`).

`nyc-nas` lists `node_exporter` on `10.10.53.1` and stayed `UP`. That port answers
inside the router's namespace. From the collector the TCP connection timed out, and
the host reading was `timeout`. The lab policy does not grant this untagged
collector `tcp:9100` to the subnet. The log had one `stats source unavailable` line
with `reason` `timeout`, and the receiver got no event for `nyc-nas`.
