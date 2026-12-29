# Design

## Context

See `proposal.md` for the reason and `specs/` for the behavior. A prototype was built on
2026-12-29, run on the live stack, and put through two security reviews that found no
vulnerability. This design keeps what worked and what those found. Prototype code is
rewritten here with its tests, not merged.

What shapes the approach:

- `presence.go` holds the only copy of the peer map and overwrites it. The old and new peer
  are together only while its lock is held.
- The learner drops a monitor's router once the route is gone, which is exactly when someone
  asks which router it was behind.
- The notifier maps transitions to events on its own goroutine, away from the prober.
- Almost nothing recorded is ever read, so memory is the wrong place for it.

## Goals / Non-Goals

**Goals:** one file format the later history work can reuse; no effect on probing, presence
or alert timing; nothing on disk that is not in the field list.

**Non-Goals:** a tailnet-wide change page or feed, a metric or search over changes, a
configurable window, client version changes, and deciding what caused a failure.

## Decisions

### D1: Two append-only files per monitor, no database

One JSON line per change, rotated by rename at 256 KiB, read only when a page or an alert
asks. 10,000 entries take 0.9 MB, 2 µs each to append and 6 ms to read in full. In memory
they took 1.2 MB for data that is rarely read.

- **bbolt** needs a written reason under the dependency rule, and offers indexed lookups that
  nothing here needs.
- **`logtail/filch`**, Tailscale's own two-file ring, is a queue: reading consumes the lines.
- **SQLite** is a larger dependency for the same job.

The rotating file is its own type and knows nothing about changes, so the history roadmap
item can store `history.jsonl` beside `changes.jsonl`. It uses `os.Root` on
`state_dir/monitors`, so no name can leave the folder.

There is no fsync. Losing the last lines in a power cut costs an explanation, not an alert.

### D2: Write once, under the monitor it happened to

A router's change goes in the router's folder only, and a page or alert for a device behind
it reads both. Copying it to every device would multiply writes by the size of the LAN. A
`router` entry in the device's own file keeps the link once the route is gone.

### D3: Compare under the presence lock, write elsewhere

`presence` compares the old and new peer while it holds its lock and passes the differences
on after releasing it. One goroutine with a 1,024-slot queue matches monitors and writes. A
full queue drops changes with one warning; it never blocks the bus. `forget` takes the same
lock as a queued write, so a late write cannot recreate a deleted monitor's folder.

### D4: Resume on Running, not on the peer list

After a tailscaled restart the bus sends the peers first and `Running` in a later message.
Comparing on the peer list recorded false changes and then stopped recording; the prototype
hit both on the live stack. The old map is kept from the disconnect until `Running`, and
`router` entries are ignored in between.

### D5: Router moves come from a learning round only

Adding, editing or deleting a monitor republishes the parent graph too. Reporting there made
an edit of the router's monitor look like a move for every device behind it. Only the end of
a learning round reports.

### D6: The event looks the change up when it is built

`openDownLocked` and `escalateLocked` ask the change log for the nearby change and put it in
the event, so every sink, retry and replay after a restart shows the same one. The read is
bounded to a few files of at most 512 KiB, on the notifier goroutine, under a lock that
already covers an fsync. `ObserveTransition` does no I/O, as now.

- **Looking it up per sink** would let two sinks disagree and would read files on each retry.
- **Waiting a few seconds** for a late report would delay a page for an optional line. The
  page shows a late change instead.

Both the page and the event measure from the time the failure started, so they agree.

### D7: One object in the payload, one line in a message

`nearby_change` is a single object. A list invites sinks to print it all, and the page
already shows the rest. The sentence is built in one Go function that the sinks share, each
with its own escaping. The page builds its own in JavaScript because its rows are worded
differently; a test runs both on the same cases.

### D8: No setting

Recording follows `state_dir`. The files are small, private to tail-watch, and hold what any
node on the tailnet can already see for the peers it can reach. The changelog says that it
starts on upgrade.

### D9: Boundaries and existing specs

- `CONTEXT.md` leaves dashboards and long-term history to Grafana. This stays inside that:
  it is about one monitor, shows 24 hours, and has no graph or query. 30 days is kept on disk
  so a later change can look further back without a new format. "Data Source of Truth" gets a
  row.
- "State directory safety" said files hold only event payloads and incident records. That
  was already out of date: UI monitors, routes and silences are there too. The delta lists
  what is stored, and narrows "URLs" and "headers" to those of sinks, because a UI monitor
  can hold an `http:` URL and non-secret `http_headers`.
- `monitor-history` still keeps nothing on disk.

## Risks / Trade-offs

- [A change near a failure is read as its cause] → the page says so in words, and the alert
  says "nearby" and "before".
- [Past state becomes visible to viewers and in chat channels] → documented under roles and
  in the payload reference. It covers monitored nodes and their routers only.
- [A flapping node fills its own file and pushes out older entries] → bounded to its own
  monitors; the endpoint limits repeats so the page stays useful.
- [Changes to unmonitored nodes use queue slots until they are matched] → overflow needs a
  stalled disk or a very large burst, and is logged.
- [A learned router keeps its folder, so another that gets the same name within a day shows
  the old one's changes] → accepted. Deleting it would lose the entry that explains the
  outage.
- [A router move during a disconnect is not recorded] → the lost route usually is, with
  `gap: true`.

## Migration Plan

Nothing to migrate. The folder appears at the first change after an upgrade. An older version
ignores the folder and the extra payload field, so a rollback needs no cleanup; removing
`state_dir/monitors` by hand is safe while tail-watch is stopped.

## Validation

### Security review (2026-12-29)

A separate reviewer read the whole branch: paths, names, access, stored data, locks. No
high or medium finding. Five smaller points were reproduced with a test, then fixed:

- The prune held the file lock for the whole walk, so an alert could wait for it (1.4 s
  with 100 full monitors). It now locks one folder at a time.
- Comparing routes was quadratic and ran on every update: 289 ms for 10,000 unchanged
  routes, under the presence lock. Unchanged lists are now skipped (8 µs) and others use a
  set.
- A learned router without any name was called after its node key. It is now `node`.
- The files closed at the start of a shutdown, so a delete in that moment left the
  changes behind. They now stay open until the process ends.
- `state_dir` was created only when a sink was configured, so recording could fail without
  one. The change log now creates it too.

### Code review (2026-12-29)

A local codex review of the whole branch gave five findings. Four were reproduced with a
test, then fixed: the daily prune joined both files into one that could pass the size limit;
a delete cleared the changes after the name was free again; a key that expires later the
same day read as expired, so an entry now carries `expired`; and a node without any name was
stored with an empty one. The fifth, that an alert reads the files under the notifier's
lock, is D6: that lock already covers the write of `notification-state.json` to the same
disk.

A second pass over the fixed branch found one more, now fixed: two changes to a node within
a millisecond were listed as one, because times were cut to the millisecond. It also noted
that a write still queued when a monitor is deleted can reach a new monitor of the same
name. That needs both requests within the milliseconds a write takes, so it is accepted.
A router move during a disconnect is under Risks.

### Live run (2026-12-29)

On the lab tailnet with `scripts/live-stack.sh`:

- `nyc-router` dropped `10.10.53.0/24`, and `nyc-nas` started failing 1 s later. The page,
  the webhook event and the Teams card named the change, and Slack accepted the alert. The
  Slack webhook was real; the Teams card went to the stack's local receiver, because no
  Teams webhook exists for live tests.
- A node was stopped. Tailscale reported it offline 14 s after its checks started failing,
  so the alert named no change and the page shows it after the failure.
- A standby took over the route: `nyc-dns` moved from `nyc-router` to `standby`, as found by
  the learner. Editing the monitor of `standby` recorded nothing.
- The collector's tailscaled restarted while the standby dropped its route. The change was
  recorded with `gap: true` and nothing else was.
- The collector restarted. Earlier changes were still listed.
