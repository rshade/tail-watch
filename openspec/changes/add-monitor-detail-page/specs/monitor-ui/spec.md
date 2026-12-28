# Spec Delta

## ADDED Requirements

### Requirement: Monitor page

The UI SHALL have a page for each monitor at `/ui/#monitor/<name>` showing only that
monitor: its state, address, interval, failure threshold and routing, links to its parent
and to the monitors behind it, its checks, and its figures. An `editor` SHALL be able to
silence it there. The browser's Back control SHALL return to the previous view.

#### Scenario: Open from the list

- **WHEN** a viewer follows the name `nyc-nas` in the list
- **THEN** the address ends in `#monitor/nyc-nas`, the page shows only `nyc-nas`, and
  reloading shows the same page

#### Scenario: Monitor no longer exists

- **WHEN** a link names a monitor that was deleted
- **THEN** the page says no monitor has that name and links to the list

### Requirement: Alert links open the monitor page

A fragment that is a monitor's name alone, `#<name>`, SHALL open that monitor's page, so
that a `<status_url>/#<target>` link works after the redirect from `/`. `#routes` and
`#monitors` SHALL keep their own meaning.

#### Scenario: Link from an alert

- **WHEN** the UI is on and an operator opens `https://monitor-nyc.example.ts.net:9109/#nyc-nas`
- **THEN** the browser shows the page of `nyc-nas`

#### Scenario: Monitor named routes

- **WHEN** a monitor is named `routes`
- **THEN** `#routes` opens the Routes page and `#monitor/routes` opens that monitor

### Requirement: Checks on the monitor page

For each check the page SHALL show its last result and age, its latency, the median,
lowest and highest latency and the number of passes in the history window, and one bar for
each of the newest 30 runs. A failed run SHALL be distinguishable without color. Failing
checks SHALL come first, with their error. Ages SHALL use the collector's clock.

#### Scenario: Failing check

- **WHEN** `icmp` passes and `tcp:445` fails with `connection refused`
- **THEN** `tcp:445` is listed first, with that error and no current latency

#### Scenario: Browser clock is wrong

- **WHEN** the browser's clock is 40 seconds ahead and a check ran 10 seconds ago
- **THEN** the page shows `10s ago`

#### Scenario: Median

- **WHEN** the latencies in the window are 9, 1 and 5 ms
- **THEN** the median is 5 ms

### Requirement: Figures on the monitor page

The page SHALL list Node, Host and Tailscale figures in one table. Every emphasized figure
SHALL move to a leading `Needs attention` group that names its source, most severe first.
That group SHALL be absent when nothing is emphasized. A Host or Tailscale figure that is a
single rate, percent or count SHALL also show its highest value and a trend over the
history window, with a gap where a reading is missing. An absent figure SHALL be left out.

#### Scenario: Disk is nearly full

- **WHEN** `disk_percent` is 93 and every other figure is normal
- **THEN** the table starts with `Needs attention` holding the disk figure, marked Host,
  and the Host group does not repeat it

#### Scenario: Nothing wrong

- **WHEN** no figure is emphasized
- **THEN** the table starts with the Node group

#### Scenario: Not a subnet router

- **WHEN** a node advertises 0 routes
- **THEN** no subnet route figure is shown

#### Scenario: Figure made of several numbers

- **WHEN** a node reports traffic by path and `1 of 2 approved` subnet routes
- **THEN** both show their current value, and neither shows a highest value or a trend

### Requirement: Monitor page without figures

When a monitor has no stats sources, its page SHALL say so, and SHALL link to its parent
when the parent has them. When it has sources but no reading yet, the page SHALL show
`Waiting for the first reading.`

#### Scenario: Web check behind a machine

- **WHEN** `bield-web` has no `stats` and its parent `bield` does
- **THEN** the page of `bield-web` links to `bield` for machine figures

### Requirement: Stats column

The list SHALL always show, without opening anything, each monitor's latest latency and
its passes in the history window, or that it is failing. A monitor with Host figures SHALL
also show CPU, memory and disk, each as a number and a bar. One whose Host source failed
SHALL say so. When another figure is emphasized, the most severe SHALL be named with a
count of the rest.

#### Scenario: Machine with node_exporter

- **WHEN** a monitor reads `cpu_percent` 2, `mem_percent` 30 and `disk_percent` 15
- **THEN** its row shows `2%`, `30%` and `15%`, each with a bar, when the page loads

#### Scenario: Exporter not running

- **WHEN** the Host source reports `refused`
- **THEN** the row says `node_exporter not running`

#### Scenario: Monitor without stats

- **WHEN** a monitor has no stats sources
- **THEN** its row shows its latency and passes only

### Requirement: List order

The list SHALL show `DOWN` monitors first, then `SUPPRESSED`, then the rest, and SHALL
keep the existing order within each group.

#### Scenario: Monitor goes down

- **WHEN** the last monitor in the list goes `DOWN`
- **THEN** it moves to the top on the next refresh

### Requirement: Updates keep the reader's place

New figures SHALL appear on the list and on the monitor page without a page reload, and
SHALL NOT move keyboard focus or close an open tooltip.

#### Scenario: Focus is kept

- **WHEN** a keyboard user has focus on a monitor's link and new figures arrive
- **THEN** the figures change and the focus stays on that link

### Requirement: Monitor page on a narrow screen

At 940px and below, the monitor page and the Stats column SHALL NOT overlap text or make
the page scroll sideways, and the figures table SHALL be one list, not a card per figure.

#### Scenario: Phone width

- **WHEN** a monitor page with every figure is open at a width of 390px
- **THEN** the page is no wider than the viewport

## MODIFIED Requirements

### Requirement: UI availability

The collector SHALL serve the monitor UI at `/ui/` only when the UI is on. When it is on,
`/` SHALL redirect to `/ui/`. When it is off, `/` SHALL be the prober status page, and
requests under `/ui/` and `/api/v1/` SHALL return 404 and change nothing. The UI SHALL be
part of the binary and SHALL NOT load scripts, styles, fonts or other resources from any
other origin.

#### Scenario: UI off

- **WHEN** the collector runs without `--ui` and `collector.ui` unset
- **THEN** `GET /ui/` and `POST /api/v1/targets` return 404, and `GET /` still returns
  the status page

#### Scenario: UI on

- **WHEN** the collector runs with `--ui` and a `state_dir`
- **THEN** `GET /ui/` returns the page and `GET /` redirects to `/ui/`

#### Scenario: No external requests

- **WHEN** the page is loaded
- **THEN** every request the page makes goes to the collector's own origin

### Requirement: Monitor list

The page SHALL list every monitor with its name, address, routing, checks, source, stats
and current alert state, and SHALL refresh without a page reload. Its site SHALL be shown
when any monitor has one. The routing column SHALL show the route name and its severity,
or the severity alone with "all sinks" for an unrouted monitor. YAML monitors SHALL be
read-only, with no edit or delete control. Each name SHALL link to that monitor's page.

#### Scenario: State updates

- **WHEN** a listed monitor goes `DOWN`
- **THEN** its row shows `DOWN` without the operator reloading the page

#### Scenario: YAML monitor is read-only

- **WHEN** a monitor has `source: config`
- **THEN** its row has no edit or delete control and is marked as coming from the config
  file

#### Scenario: Routing column

- **WHEN** monitor `pg-primary` names route `db-team` (`page`) and `nyc-printer` has
  `severity: warn` and no route
- **THEN** `pg-primary`'s row shows `db-team` and `page`, and `nyc-printer`'s row shows
  `warn` and "all sinks"

#### Scenario: No sites configured

- **WHEN** no monitor has a `site`
- **THEN** the list has no Site column

### Requirement: Stats read failures in the UI

A source that failed SHALL show `unavailable` and a plain reason with the likely fix, such
as the tailnet policy for `timeout`. For `refused` it SHALL name `node_exporter` for Host
and `tailscale set --webclient` for Tailscale, and not the other. Text from an exporter MUST be inserted as text, never as HTML.

#### Scenario: Blocked by policy

- **WHEN** the Host source reports `timeout`
- **THEN** the Host group says it timed out and to check the grant for that port

#### Scenario: Stats request fails

- **WHEN** `GET /api/v1/stats` fails after figures were shown
- **THEN** the open monitor page shows `Current figures are unavailable.` and no old figures, and
  the figures return after the next request that succeeds

#### Scenario: Partly available

- **WHEN** Host reports `refused` and Tailscale was read
- **THEN** the Host group names `node_exporter` and the Tailscale group shows its figures

### Requirement: Stats emphasis

Color SHALL be advisory and never the only signal: the number is always shown. Meters
change at 75% and 90%. Unapproved routes, policy drops, send errors, health warnings, a
key expiring within 14 days, and IP forwarding off on a node that is primary for a route
SHALL be emphasized.

#### Scenario: Forwarding off on a router

- **WHEN** a node is primary for `10.20.0.0/16` and `ip_forwarding` is false
- **THEN** IP forwarding is shown as `off`, emphasized

## REMOVED Requirements

### Requirement: Stats row

**Reason**: The Stats column always shows the main figures, and the monitor page shows the
rest.

**Migration**: Follow the monitor's name to its page.

### Requirement: Stats row updates in place

**Reason**: The row is gone. "Updates keep the reader's place" covers the list and the
monitor page.

**Migration**: None.

### Requirement: Stats row on a narrow screen

**Reason**: The row is gone. "Monitor page on a narrow screen" replaces it.

**Migration**: None.
