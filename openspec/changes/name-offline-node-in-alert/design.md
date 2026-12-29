# Design

## Context

See proposal.md for the motivation. The notifier builds a down event once and asks
`changeLog.nearby(name, router, start)` for one change; `start` is when the checks began to
fail. The log already holds a late offline report by then if Tailscale sent one, but
`nearby` skips every change after `start`.

The monitor page marks the closest change from 15 minutes before to 2 minutes after the
start, whatever its kind.

## Goals / Non-Goals

**Goals:** use what is already on disk when the event is built, with the same lookup, reads
and lock as now.

**Non-Goals:** waiting for a report, sending a second message when one arrives, asking
tailscaled for the node's state, or changing the page, the payload fields or the files.

## Decisions

### D1: Only `offline` counts after the start

A node that stops answering is first seen by the checks and only later by Tailscale, so a
late offline report describes something that had probably happened by the start. A route, tag
or key change has no such delay: after the start it is as likely a consequence, such as a
router's route moving to a standby. Counting every kind was rejected for that reason. `left`
was too: it means someone removed the node, which is reported at once.

### D2: The closest change wins, before or after

One rule for both sides, and the one the page uses. Always preferring the offline report was
considered: it would hide a route dropped seconds before the failure, which says more.

The page can still mark a different change, because it also counts other kinds after the
start and changes that came after the alert.

### D3: Two minutes, the page's limit

The Go constant has the same value as `NEAR_AFTER_MS` in `ui/detail.js`, and a test compares
them. With the example config (`interval: 30s`, `fail_threshold: 3`) an alert goes out 60 to
90 seconds after the first failure, well inside it. The limit matters for an escalation,
which can come hours after the start.

### D4: A node that came back does not count

`around` lists changes newest first, so an `online` met before the `offline` of the same node
means it is back. Naming it as offline would then be wrong.

### D5: The sentence says "reported"

`14s after` would read as if the node went offline after its checks failed. `reported 14s
later` says what is known: when Tailscale told the collector. `gap` adds nothing to that, so
`or earlier` is left out.

### D6: Boundaries and existing specs

No `CONTEXT.md` boundary is crossed. This changes one rule of `add-recent-changes`: a nearby
change had to come before the failure. That change is not archived yet, so this one is
stacked on it, and must be archived after it.

## Risks / Trade-offs

- [Tailscale often reports a dead node too late, or not for many minutes] → the line is
  missing, as today, and the alert is not held up. The live run below named the node in 2
  of 13 outages, so this helps some outages and must not be relied on. The payload
  reference says so.
- [A receiver may assume `at` is never later than `since`] → `nearby_change` is not in a
  release yet, and the payload reference will say so.
- [The offline report is still queued when the event is built] → the line is missing, as
  today. The alert does not wait for the queue.
- [A node that is offline for another reason, such as a stopped tailscaled on a host that is
  still up] → the line says what was reported and does not claim a cause.

## Migration Plan

Nothing to migrate. Rolling back only drops the line for late reports.

## Validation

### Live run (2026-12-29)

On the lab tailnet with `scripts/live-stack.sh`, `interval: 10s` and `fail_threshold: 3`.
Alerts went out 23 to 26 s after the first failed check. Containers were stopped (`docker
stop`), killed (`docker kill`) or, for the router once, taken down with `tailscale down`,
which also ended its container. Delays are from the start of the failure.

| Node | Outage | Reported offline | In the alert |
| --- | --- | --- | --- |
| `office-pi` | stopped | 8 s | yes |
| `office-pi` | stopped | not within 198 s | no |
| `office-pi` | killed, twice | not within 195 s | no |
| `build-box` | killed | 39 s | no, sent at 26 s |
| `build-box` | killed | 15 s | yes |
| `build-box` | killed | not within 199 s | no |
| `build-box` | stopped | 14 s, and online again in the same millisecond | no |
| `nyc-router` | killed | not within 9 min | no |
| `nyc-router` | stopped twice, killed once | not within 200 s | no |
| `nyc-router` | `tailscale down` | not within 3.5 min | no |

- The two alerts that named the node read as in the spec, and every alert went out on time.
- For the killed router, `tailscale status` on the collector still said online after 9
  minutes, so the report was missing and not lost by tail-watch. Why is not known.
- A late router report was therefore never seen live. Only the unit tests cover it.
- A node that is reported offline and online at once while it is down is not named (D4).
