# Show machine and Tailscale stats

Show what a machine and its tailscaled are doing now, beside the monitor.
Readings never change an alert, and they are not stored.

The meaning of each figure, the read limits and every failure reason are in
[Stats](../reference/stats.md).

## Requirements

- The monitor UI is on. With the UI off, tail-watch logs one warning and
  reads nothing. `--once` does not read stats.
- `node_exporter` 1.x already running on the host, on Linux, when you list
  `node_exporter`. The default port is `9100`.
- tailscaled 1.78.0 or later, and `tailscale set --webclient` on that node,
  when you list `tailscale`. The port is `5252` and cannot be changed.
- A grant from `tag:monitor` to each port. See
  [Write the ACLs](acls.md).

`node_exporter` works for a LAN address behind a subnet router. `tailscale`
does not: that address is not a Tailscale node. `collector.local_only` rejects
every `stats` entry.

Port `5252` is also the node's read-only web client. Grant it to
`tag:monitor` only.

## Add the sources

1. On each node whose tailscaled figures you want:

   ```bash
   tailscale set --webclient
   ```

2. List the exporters on the YAML target. A monitor created in the UI cannot
   set `stats`; the API rejects the field.

   ```yaml
   targets:
     - name: nyc-router
       addr: nyc-router
       checks: [tsping]
       stats: [node_exporter, tailscale]

     - name: nyc-nas
       addr: 10.20.0.50
       parent: nyc-router
       checks: [icmp]
       stats: [node_exporter]
   ```

   `node_exporter:9101` reads that port instead of `9100`. Omit `stats`, or
   set `stats: []`, to read nothing.

3. Turn the UI on and restart. See
   [Manage monitors in the UI](monitor-ui.md).

`check-config` accepts the key and does not contact an exporter.

## Verify

1. Open the monitor list. Each YAML monitor that lists `stats` has a
   **Stats** button. A monitor with no sources has none. Viewers and editors
   both see the button.
2. Click **Stats**. Before the first read the row says
   `Waiting for the first reading.`
3. Wait for the next read (every 15 seconds). Gauges appear on the first
   reading. Rates show `…` until the second reading, then a number.
4. Stop `node_exporter`. The monitor stays in its alert state, no event is
   sent, and the Host line names the read failure. Start it again and the
   figures return. The log has one `stats source unavailable` and one
   `stats source recovered`.

A full disk, a high CPU reading, or an ACL drop does not send an event.
