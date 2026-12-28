# Design

## Context

See proposal.md for why. What shapes the approach:

- `prober` keeps ten results per check, and only for its own HTML page. It records no
  latency for a failure, so its two lists do not line up after one.
- Every check result already passes through `publisher.publish`, which delivers it to each
  `resultConsumer` in completion order per target (`results.go`).
- `statsReader` keeps the last two scrapes and one computed view per target (`stats.go`).
- Sinks link to `<status_url>/#<target>`. The status page has no element ids, so the
  fragment has never done anything.
- The status page template, in `tailscale.com/prober`, loads `sortable.min.js` from
  jsDelivr at `@latest`. The page shares an origin with `/api/v1`, so whoever controls that
  file could change monitors as the person viewing it.
- A clickable prototype against a live collector settled the layout. It lives in a scratch
  worktree and is a reference, not code to merge: its server scrapes the status page.

## Goals / Non-Goals

**Goals:**

- One small in-memory store that both endpoints read.
- Existing alert links work with no config change and no change to a sink.

**Non-Goals:**

- A storage interface for the later on-disk version. Adding one now would guess at it.

## Decisions

### D1. Replace the "Not an NMS" boundary with a statement of what tail-watch is

`CONTEXT.md` says of exporter readings: "No history, no graphs, no alerts on those
readings". This change crosses the first two on purpose. A value with no recent past
cannot answer "is this getting worse", which is what someone opening an alert asks.

The rule was there to keep tail-watch from growing into a dashboard tool. A list of banned
features does that badly: it forbids a trend line and says nothing about a query box. So
the "Not an NMS" entry under "Technical Boundaries" is removed, and "Core Architectural
Identity" opens with this paragraph, before the existing one:

> tail-watch monitors the nodes on your tailnet and notifies you when something is wrong.
> It has monitors that only make sense on a tailnet (`tsping`, node key expiry, subnet
> router dependencies) and the general ones network and systems admins rely on (ICMP,
> TCP, HTTP, TLS, DNS). It is lightweight, it works with tools operators already know,
> such as `node_exporter`, Prometheus, Slack and PagerDuty, and it adds a little Tailscale
> magic. It shows enough about one monitor to help you answer its alert, and leaves
> dashboards and long-term history to tools like Grafana.

The last sentence is the limit. The "Not an NMS" line under "Boundary Safeguards" in
`ROADMAP.md` becomes:

> - Shows enough about one monitor to help answer its alert. Dashboards and long-term
>   history belong to tools like Grafana.

What the old entry also banned:

- Alerts on a reading stay forbidden by the `target-stats` spec.
- An agent is ruled out by "lightweight" and "tools operators already know".
- SNMP polling is no longer ruled out. A proposal for it would be judged on its merits.

The other technical boundaries do not change. A later change may make the 30 minutes
configurable or keep them across a restart, as long as the window stays short and about
one monitor. It still has to justify its storage engine under the dependency rule.

*Alternative:* keep a "Not Grafana" entry with a list of what is refused. Rejected: it
repeats the last sentence and invites arguing about what the list leaves out.

*Alternative:* link to Grafana for trends. Rejected: it needs a Prometheus server, which
the target user may not have. It stays the answer for anything longer or wider.

### D2. Record runs from the publisher

A `historyStore` in `history.go` implements `resultConsumer`. It sees every run, rechecks
included, with its error and latency together. It takes `a.clock`, does no I/O, and holds
its own mutex only to append, so it cannot delay the alerter. It is added only when the UI
is on.

A result that arrives after its target was edited or deleted is dropped by comparing the
result's target with the registered one, so an old run cannot recreate discarded history.

*Alternative:* scrape `prober`'s history. Rejected: ten runs, with latencies that do not
match results.

### D3. Record readings at the end of a stats round

`statsReader` hands each target's computed view to the store after `attachNodes`. Only
numeric figures are kept, in a fixed struct of optional floats and not as
`map[string]any`, so 120 readings of 50 targets stay around a megabyte.

Measured with `BenchmarkHistoryMemory`: 13.42 MiB for 200 monitors, each with two checks
at the 360-run cap and 120 readings.

### D4. Two endpoints, and `/api/v1/targets` unchanged

The list polls every five seconds and rebuilds its rows when the targets response changes.
Latency changes on every run, so putting it there would rebuild the rows each time and
lose keyboard focus. `/summary` is small and paints cells in place. `/history` is fetched
only for the open monitor. It carries `now` because the browser's clock can be wrong: the
prototype showed "57s ago" for a check that runs every 30 seconds.

### D5. Redirect `/`, and let the browser carry the fragment

`GET /{$}` answers `302` to `/ui/`. A browser keeps the original fragment when `Location`
has none, so `/#nyc-nas` becomes `/ui/#nyc-nas`, which the UI treats as the monitor's
page. Links already posted in Slack start working, and no golden file changes.

`302` and not `301`: a cached permanent redirect would outlive turning the UI off.

*Alternative:* change the sinks to `/ui/#monitor/<name>`. Rejected: a sink does not know
whether the UI is on, and old messages would stay broken.

### D6. Neutralize the CDN script with a response header

The template belongs to `tailscale.com`, so a wrapper sets
`default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'`
on that page. The browser then refuses the script. The cost is click-to-sort. This is a
workaround under the dogfooding rule in `CONTEXT.md`: record it in `ROADMAP.md`, and
report both the unpinned script and the unsorted median to Tailscale.

*Alternative:* our own template. Rejected: more to maintain for a debug page.

### D7. Split the UI script

`app.js` is over 1,700 lines. The monitor page goes in `ui/detail.js`, and the helpers
both need (`$`, `el`, `api`, the formatters and the `stats` block) move to `ui/lib.js`.
Both files import from it, so there is no import cycle. The pure blocks keep their marker
comments, because the bun tests extract them by those markers. There is still no build
step.

### D8. Charts are hand-written SVG

Bars and lines are a few elements each. A chart library would be a third-party dependency
for something this small. A failed run is a full-height bar with a notch as well as the
down color, so it does not rely on color.

## Risks / Trade-offs

- [Memory grows with monitors] → Fixed caps per check and per monitor. A test asserts the
  caps, and a benchmark reports bytes for 200 monitors.
- [Someone scrapes `/` for the status page] → Marked breaking in `CHANGELOG.md`, which
  names `/debug/probes`. `/metrics` is the supported machine interface.
- [30 bars and a 30-minute pass count cover different spans] → The bar tooltip shows each
  run's age, and the column headings say what they cover.
- [`target-degrade` also edits list rows] → This branch has no Degraded badge. Whichever
  change lands second shows it on the list and on the monitor page.
- [A monitor named `routes` or `monitors`] → Its bare alert link opens that view.
  `#monitor/<name>` always works.

## Live verification

Run on the lab tailnet with `scripts/live-stack.sh` on 2026-12-28:

- `/` answered `302` to `/ui/`, `/debug/probes` answered `200` with the policy header, and
  an unknown path answered `404`.
- The page of `nyc-router` showed Node, Host and Tailscale figures from both sources.
  Stopping `node_exporter` for 50 seconds left a gap in the Host trends only.
- Pausing the router and a second node sent Slack alerts to the local receiver, linking to
  `<status_url>/#nyc-router` and `/#lab-printer`. Opening the second link as sent showed that
  monitor's page, through the redirect.
- It found that an editor's list was wider than its panel at every window size, which cut
  off **Edit** and **Delete**. The page is now at most 1360 pixels wide, the buttons can wrap, and
  the list turns into cards under 1200 pixels. `TestUIBrowserEditorListFits` covers it.
- `disk_percent` was absent there, because the fixture container reports no `/`
  filesystem. The browser tests cover it.

## Migration Plan

Deploy the binary. No config or state changes. To roll back, restore the old binary:
nothing was written to disk.
