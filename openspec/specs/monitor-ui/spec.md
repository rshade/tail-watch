# monitor-ui Specification

## Purpose

Gives an operator a small browser page, served by the collector itself, to see every
monitor and to add, edit and delete the ones created through the UI.

## Requirements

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

### Requirement: UI response headers

When the UI is on, responses under `/ui/` SHALL send a `Content-Security-Policy` that
permits only
same-origin resources (`default-src 'self'; base-uri 'none'; form-action 'self';
frame-ancestors 'none'`), `X-Content-Type-Options: nosniff` and `Cache-Control: no-cache`.

#### Scenario: Page headers

- **WHEN** `GET /ui/` is served with the UI on
- **THEN** the response carries that `Content-Security-Policy`,
  `X-Content-Type-Options: nosniff` and `Cache-Control: no-cache`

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

### Requirement: Add and edit form

The page SHALL provide a form to add a monitor and to edit a UI-created one, covering
`name`, `addr`, `site`, routing (a `route`, or a `severity` with no route), `parent`,
`network`, `insecure_tls`, `checks`, `interval`, `timeout`, `fail_threshold`,
`recover_threshold`, `flap_limit` and `flap_window`. The name field SHALL be read-only
when editing. Server validation errors SHALL be shown next to the field they name.

#### Scenario: Validation error shown per field

- **WHEN** the operator submits a TCP row with port `70000`
- **THEN** the form shows the server's error on that row and creates nothing

#### Scenario: Name is fixed on edit

- **WHEN** the operator edits an existing UI-created monitor
- **THEN** the name field cannot be changed

### Requirement: Parent field choices

The form's parent field SHALL offer only monitors that have exactly one `icmp` or one
`tsping` check.

#### Scenario: Only reachability monitors offered as parent

- **WHEN** monitor `lab-router` has the single check `icmp`, `lab-nas` has `tcp:445`,
  and the operator opens the form to add a monitor
- **THEN** the parent field offers `lab-router` and does not offer `lab-nas`

### Requirement: Check rows

The `checks` field SHALL be a list of check rows, not text in the check syntax. The list
SHALL start empty when the form opens to add a monitor. The operator SHALL add a row with
an "Add check" control and remove any row with its own control. A row SHALL have a type of
ICMP, TSPing, TCP, TLS, Node key expiry or HTTP, except a Custom row (see "Check rows
when editing"). A TCP row and a TLS row SHALL each have a port.

#### Scenario: Form opens with no checks

- **WHEN** the operator opens the form to add a monitor
- **THEN** the checks list has no rows and an "Add check" control

#### Scenario: Remove a row

- **WHEN** the operator adds two rows and removes the first
- **THEN** only the second remains and is the one sent

### Requirement: HTTP check rows

An HTTP row SHALL have a scheme (`http` or `https`), an optional port, a path and an
optional text the body must contain, and its host SHALL be taken from the address field
when the form is submitted, with an IPv6 address in brackets.

#### Scenario: HTTP row takes its host from the address

- **WHEN** the address is `10.20.0.50` and the operator adds an HTTP row with scheme
  `https`, port `5001`, path `/` and text `DSM`
- **THEN** the form sends `http:https://10.20.0.50:5001/|DSM`

#### Scenario: HTTP host follows an address change

- **WHEN** the operator adds an HTTP row and then changes the address from `nas` to `nas2`
- **THEN** the form sends a URL whose host is `nas2`

#### Scenario: IPv6 address is bracketed

- **WHEN** the address is `fd7a:115c:a1e0::1` and the operator adds an HTTP row with path
  `/`
- **THEN** the form sends `http:http://[fd7a:115c:a1e0::1]/`

### Requirement: Expiry window and severity rows

A TLS row and a Node key expiry row SHALL each have an optional expiry window and a
severity of monitor severity, `warn` or `page`. On submit, a TLS or Node key expiry
severity with no window SHALL be sent as window `7d`.

#### Scenario: TLS row with a window and a severity

- **WHEN** the operator adds a TLS row with port `443`, window `14d` and severity
  `warn`, and another with port `443`, window `3d` and severity `page`
- **THEN** the form sends `tls:443|14d|warn` and `tls:443|3d|page`

#### Scenario: TLS severity without a window

- **WHEN** the operator adds a TLS row with port `443`, no window and severity `warn`
- **THEN** the form sends `tls:443|7d|warn`

#### Scenario: Node key expiry row with a window and a severity

- **WHEN** the operator adds a Node key expiry row with window `14d` and severity
  `warn`, and another with no window and severity `page`
- **THEN** the form sends `key-expiry:14d|warn` and `key-expiry:7d|page`

#### Scenario: Invalid TLS window reported on its row

- **WHEN** the operator saves a TLS row with port `443` and window `2w`
- **THEN** the server's invalid TLS window error is shown on that row and nothing is
  saved

### Requirement: Check rows on submit

On submit the form SHALL send each row, in order and without dropping any, as the
existing check string (`icmp`, `tsping`, `tcp:<port>`,
`tls:<port>[|<window>[|<severity>]]`, `key-expiry[:<window>[|<severity>]]`,
`http:<url>[|<text>]`). The form SHALL NOT reject an empty list itself: the server's
validation SHALL decide. A server error that carries a row index SHALL be shown on that
row, and one without an index SHALL be shown with the list.

#### Scenario: Empty checks fail, then a check succeeds

- **WHEN** the operator fills name and address, saves with no rows, then adds a TCP row
  with port `445` and saves
- **THEN** the first save creates nothing and shows the server's "checks must not be
  empty" message with the list, and the second save creates the monitor with `tcp:445`

#### Scenario: Incomplete row is reported on its row

- **WHEN** the operator adds an ICMP row and a TCP row with no port and saves
- **THEN** the error is shown on the second row and the first row is unmarked

### Requirement: Check rows when editing

When editing, the form SHALL show the monitor's existing check strings as rows. A string
that no row type can express, or an HTTP string whose host is not the address, SHALL be
shown as a Custom row holding the raw string and SHALL be sent unchanged.

#### Scenario: Edit shows rows

- **WHEN** the operator edits a monitor stored with `icmp`, `tcp:445` and
  `http:https://10.20.0.50:5001/|DSM` at address `10.20.0.50`
- **THEN** the form shows an ICMP row, a TCP row with port `445`, and an HTTP row with
  scheme `https`, port `5001`, path `/` and text `DSM`

#### Scenario: Edit shows a TLS row

- **WHEN** the operator edits a monitor whose stored check is `tls:443`
- **THEN** the form shows a TLS row with port `443` and sends `tls:443`

#### Scenario: Unparseable check kept as a Custom row

- **WHEN** the operator edits a monitor whose stored check is `snmp:1`
- **THEN** the form shows a Custom row holding `snmp:1` and sends it unchanged, and the
  server's error for it is shown on that row

#### Scenario: HTTP check for another host kept as a Custom row

- **WHEN** a stored check is `http:http://other.lab/` and the address is `nas.lab`
- **THEN** the form shows it as a Custom row, not as an HTTP row with a different host

#### Scenario: Edit shows TLS tiers

- **WHEN** the operator edits a monitor stored with `tls:443|14d|warn`
- **THEN** the form shows a TLS row with port `443`, window `14d` and severity `warn`

#### Scenario: Edit shows Node key expiry tiers

- **WHEN** the operator edits a monitor stored with `key-expiry` and `key-expiry:14d|warn`
- **THEN** the form shows a Node key expiry row with empty window and monitor severity,
  and a Node key expiry row with window `14d` and severity `warn`

### Requirement: Delete confirmation

Deleting from the page SHALL ask the operator to confirm. When the monitor is `DOWN`,
the confirmation SHALL say that deleting it closes its open incident.

#### Scenario: Confirm deleting a down monitor

- **WHEN** the operator deletes a monitor that is `DOWN`
- **THEN** the page states that its open incident will be closed and deletes only after
  confirmation

#### Scenario: Cancelled delete

- **WHEN** the operator cancels the confirmation
- **THEN** the monitor is unchanged

### Requirement: Address suggestions

The add and edit form SHALL offer the peers from the peer list as suggestions for the
address field. A suggestion SHALL show the peer's Tailscale IP, tags and online state so
the operator can tell peers apart. The suggestions SHALL be fetched when the form opens,
and free-text entry SHALL always remain possible: an empty list, an unseeded list, or a
failed fetch SHALL NOT block, change or delay submitting an address the operator typed.

#### Scenario: Suggestion shows what distinguishes peers

- **WHEN** two peers are offered
- **THEN** each suggestion shows its Tailscale IP, its tags and whether it is online

#### Scenario: Empty or unseeded list

- **WHEN** the peer list is empty or `seeded` is false
- **THEN** the form shows no suggestions and the operator can type any address and
  submit it

#### Scenario: Peer list cannot be fetched

- **WHEN** the request for the peer list fails
- **THEN** the form still opens, no error blocks it, and a typed address is submitted as
  usual

### Requirement: Choosing an address suggestion

Choosing a suggestion SHALL fill the address field with the peer's `name`, or with its
first Tailscale IP when the peer has no name, and SHALL also fill the name field with that
same value when the name field is empty or still holds a value the suggestions filled
earlier. A name the operator typed SHALL NOT be overwritten, and the name field of an
existing monitor SHALL NOT change.

#### Scenario: Pick a peer

- **WHEN** the operator opens the form and chooses the suggestion `lab-nas`
- **THEN** the address field holds `lab-nas` and the name field holds `lab-nas`

#### Scenario: Typed name is kept

- **WHEN** the operator types the name `nas` and then chooses the suggestion `lab-nas`
- **THEN** the address field holds `lab-nas` and the name field still holds `nas`

#### Scenario: Another suggestion replaces a filled name

- **WHEN** the operator chooses `lab-nas` and then chooses `nyc-router`
- **THEN** both fields hold `nyc-router`

#### Scenario: Editing keeps the name

- **WHEN** the operator edits an existing monitor and chooses a suggestion
- **THEN** the address field changes and the name field does not

### Requirement: Subnet router hint

When the typed address is an IP address that falls inside the `routes` of a peer, the
form SHALL show which peer handles it. The parent field SHALL be unchanged by
suggestions.

#### Scenario: Address behind a subnet router

- **WHEN** the operator types `10.20.0.50` and `nyc-router` is primary for `10.20.0.0/16`
- **THEN** the form shows that `nyc-router` handles that address, and the parent field
  is not changed

#### Scenario: Address handled by no peer

- **WHEN** the operator types `192.168.99.1` and no peer routes it
- **THEN** the form shows no handling peer

### Requirement: Probe-gated save

Before saving from the add or edit form, the page SHALL send the definition to
`POST /api/v1/probe`. When every check is `ok`, the page SHALL save without further
confirmation. When any check is not `ok`, the page SHALL ask the operator to confirm,
listing each failing check with its error, and SHALL save only on confirmation;
declining SHALL return to the form with every value intact and the rows of the failing
checks marked. The gate SHALL apply equally to adding and to editing a monitor.

#### Scenario: Passing probe saves immediately

- **WHEN** the operator saves a new monitor whose checks all pass the probe
- **THEN** the monitor is created with no extra confirmation and the list shows it

#### Scenario: Failing probe asks to confirm

- **WHEN** the probe reports `tcp:443` with `connection refused`
- **THEN** the page asks to confirm, naming `tcp:443` and its error, and saves only
  after the operator confirms

#### Scenario: Declining returns to the form

- **WHEN** the operator declines the confirmation
- **THEN** nothing is saved, the form keeps every entered value, and the row of the
  failing check is marked

#### Scenario: Edit is gated too

- **WHEN** the operator edits a UI-created monitor so its check would fail and saves
- **THEN** the same confirmation appears and the replace happens only after it

### Requirement: Probe-gated save errors

A static validation failure from the probe SHALL be shown as field and row errors and
SHALL save nothing, as a failed save does today. When the probe call itself cannot be
made or fails, the page SHALL show that error and SHALL save nothing.

#### Scenario: Invalid definition shows field errors

- **WHEN** the probe answers 422 for a TCP row with port `70000`
- **THEN** the error is shown on that row, no confirmation is offered, and nothing is
  saved

#### Scenario: Probe unreachable

- **WHEN** the probe request itself fails
- **THEN** the page shows the error and saves nothing

### Requirement: Check control probes

The form's check control SHALL send the definition to `POST /api/v1/probe` and show
the per-check results, each check with its outcome and latency, rather than only
whether the definition is well-formed. The results shown SHALL NOT block saving: they
inform, and the save gate decides.

#### Scenario: Check shows per-check results

- **WHEN** the operator uses the check control on a definition with `icmp` and
  `tcp:443`, `icmp` passing and `tcp:443` refused
- **THEN** the form shows `icmp` as passing with its latency and `tcp:443` as failing
  with `connection refused`

### Requirement: Route picker

The form's routing field SHALL be one control offering every route, YAML and UI, and
two unrouted choices, `page` and `warn`, which send to every sink. Each route option SHALL
show the route's name, severity and sink names. Choosing a route SHALL send `route` and no
`severity`; choosing an unrouted choice SHALL send `severity` and no `route`.

#### Scenario: Route option shows its destinations

- **WHEN** route `db-team` has severity `page` and sinks `pagerduty` and `ops-slack`
- **THEN** its option shows `db-team`, `page`, `pagerduty` and `ops-slack`

#### Scenario: Choosing a route

- **WHEN** the operator chooses `db-team` and saves
- **THEN** the definition sent has `route: db-team` and no `severity`

### Requirement: Route picker selection and fallback

When the form opens to add a monitor, the unrouted `page` choice SHALL be selected. When
editing, the monitor's stored route or severity SHALL be selected. If the routes cannot be
fetched, the unrouted choices SHALL still be offered and the form SHALL still save.

#### Scenario: Routes unavailable

- **WHEN** the request for routes fails
- **THEN** the routing field offers `page` and `warn` and the monitor can be saved

### Requirement: Severity explanation

The form SHALL explain, next to the routing field and without the operator opening
anything, what each severity means: `page` is for failures someone must act on now,
reaches sinks that accept page events, and carries a Slack mention when one is
configured; `warn` is for failures that should be seen but never wake anyone, and is
dropped by sinks whose `min_severity` is `page`. It SHALL also say that flapping is always
sent as `warn`, and that a recovery goes wherever its down went.

#### Scenario: Explanation visible

- **WHEN** the operator opens the add form
- **THEN** the text describing `page` and `warn` is shown beside the routing field

### Requirement: Routing preview in the form

The form SHALL show, for the current values, where a `target.down` and a
`target.flapping` would be sent, using `POST /api/v1/route-preview`. Each sink SHALL be
shown as sent, dropped with the reason in words (for example "not in route", "filtered by
site", "below this sink's minimum severity"), or unknown. The preview SHALL update when the
routing field, site, name or address changes, without the operator saving.

#### Scenario: Preview names a dropped sink

- **WHEN** the operator picks route `db-team` (`[pagerduty, ops-slack]`) for a monitor
  in site `lab`, and `pagerduty` matches only site `nyc`
- **THEN** the preview shows `ops-slack` as sent and `pagerduty` as filtered by site

#### Scenario: Preview follows edits

- **WHEN** the operator changes the site from `lab` to `nyc`
- **THEN** the preview updates and shows `pagerduty` as sent

### Requirement: Routing preview is advisory

When every sink drops the `target.down`, the form SHALL warn that this monitor's outage
would notify no one. The preview SHALL inform only: it SHALL NOT block or change saving,
and a failed preview SHALL NOT block the form.

#### Scenario: Nobody would be told

- **WHEN** every sink would drop the monitor's `target.down`
- **THEN** the form shows a warning that this monitor's outage would notify no one, and
  saving is still possible

### Requirement: Routes page

The UI SHALL provide a Routes page, reachable from the monitor page, that lists every
sink read-only with its name, type and filters, and every route with its name, severity,
sinks, mention, source and the monitors that use it. A route with `missing_sinks` SHALL
show those sinks as missing. YAML routes SHALL be read-only. The page SHALL say that
sinks are defined in the config file.

#### Scenario: YAML route is read-only

- **WHEN** a route has `source: config`
- **THEN** it has no edit or delete control and is marked as coming from the config file

#### Scenario: Missing sink shown

- **WHEN** a UI route reports `missing_sinks: ["db-hook"]`
- **THEN** its row marks `db-hook` as missing from the config

### Requirement: Route editing on the Routes page

The Routes page SHALL let the operator add a UI route, edit one (the name fixed), and
delete one, choosing sinks from the configured sink names. Server validation errors SHALL
be shown next to the field they name. Deleting SHALL ask to confirm; a refused delete
SHALL show the monitors that still use the route.

#### Scenario: Add a route

- **WHEN** the operator adds route `db-team` with severity `page` and sink `db-hook`
- **THEN** the route is created and appears as an option in the monitor form's routing
  field

#### Scenario: Route in use cannot be deleted

- **WHEN** the operator deletes `db-team` while `pg-primary` uses it
- **THEN** the page shows that `pg-primary` still uses it and the route remains

### Requirement: Role-aware controls

When the UI loads, it SHALL request `GET /api/v1/me` and adapt to the `role` it returns.
For `editor` the UI SHALL behave as it does with authorization off. For `viewer` it SHALL
list monitors, routes and sinks and SHALL hide or disable Add, Edit, Delete and Save
controls on monitors and routes. The UI SHALL show the caller's login, or node name for
a tagged node, and role.

#### Scenario: Viewer sees a read-only list

- **WHEN** a `viewer` opens the UI
- **THEN** the monitor list shows and there is no Add control

#### Scenario: Editor unchanged

- **WHEN** an `editor` opens the UI
- **THEN** Add, Edit and Delete work as with authorization off

### Requirement: UI without a role

For an empty role the UI SHALL show a message that the tailnet policy has not granted
this user a role, or, when `identified` is false, that the caller could not be
identified, and SHALL show no monitor data. While the role is empty, or a request for it
failed, the UI SHALL ask again on its refresh interval and SHALL NOT treat a failed
request as an empty role.

#### Scenario: No role

- **WHEN** a caller with no role opens the UI
- **THEN** the page shows that no role was granted and lists no monitors

### Requirement: Refused writes name the missing role

When authorization is on, a write the role check refuses with 403 SHALL be shown as an
error naming the missing role.

#### Scenario: Server refusal shown

- **WHEN** an `editor`'s save is refused with 403 because the policy changed
- **THEN** the form shows an error naming the missing role and the monitor is not saved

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
