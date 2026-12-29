// The page for one monitor, at #monitor/<name>, and the Stats cell of the list.
import {
  $, STATS_KEY_WINDOW_MS, api, app, badge, canWrite, cell, degradedBadge, degradedNotes, el, entryOf, formatBits,
  formatNum, formatUptime, hasStats, meterTone, repaint, routingText, silenceNote, statsReason,
} from "./lib.js";

const SVG = "http://www.w3.org/2000/svg";
const RUN_SLOTS = 30;
const CHANGE_ROWS = 10;
const page = { name: "", history: null, changes: null, older: false, failed: false, pending: false, asked: 0, answered: 0, actions: {} };

// --- detail: pure, no DOM; ui_detail_test.go runs this block ---
const MONITOR_PREFIX = "#monitor/";
const VIEW_HASHES = ["", "#", "#monitors", "#routes"];

function monitorHash(name) {
  return MONITOR_PREFIX + encodeURIComponent(name);
}

// monitorFromHash is the monitor a fragment names, or "" for another view. A
// bare #<name> is what an alert's status link carries.
function monitorFromHash(hash) {
  if (VIEW_HASHES.includes(hash)) return "";
  try {
    return decodeURIComponent(hash.slice(hash.startsWith(MONITOR_PREFIX) ? MONITOR_PREFIX.length : 1));
  } catch {
    return "";
  }
}

function formatMs(ms) {
  if (typeof ms !== "number") return "–";
  if (ms < 1) return `${Math.max(1, Math.round(ms * 1000))} µs`;
  if (ms < 10) return `${formatNum(ms)} ms`;
  if (ms < 1000) return `${Math.round(ms)} ms`;
  return `${formatNum(ms / 1000)} s`;
}

function median(values) {
  if (values.length === 0) return null;
  const sorted = [...values].sort((a, b) => a - b);
  const mid = Math.floor(sorted.length / 2);
  return sorted.length % 2 ? sorted[mid] : (sorted[mid - 1] + sorted[mid]) / 2;
}

function runStats(runs) {
  const passes = runs.filter((run) => run.ok);
  const ms = passes.map((run) => run.latency_ms).filter((value) => typeof value === "number");
  return {
    latest: runs.at(-1) ?? null,
    passed: passes.length,
    total: runs.length,
    median: median(ms),
    low: ms.length ? Math.min(...ms) : null,
    high: ms.length ? Math.max(...ms) : null,
  };
}

function failing(check) {
  const latest = check.runs.at(-1);
  return Boolean(latest) && !latest.ok;
}

function failingFirst(checks) {
  return [...checks].sort((a, b) => Number(failing(b)) - Number(failing(a)));
}

// ago takes both times from the collector, whose clock may differ from the
// browser's.
function ago(iso, now) {
  const secs = Math.round((now - Date.parse(iso)) / 1000);
  if (!Number.isFinite(secs)) return "";
  return secs < 2 ? "just now" : `${formatUptime(secs)} ago`;
}

// numberRow is one figure that is a single number. extra adds what its value
// means. A figure that is absent has no row, and one still waiting for its
// second reading shows an ellipsis.
function numberRow(source, values, key, label, format, extra = () => ({})) {
  const value = values[key];
  if (value !== null && typeof value !== "number") return null;
  return {
    label, value: value === null ? "…" : format(value), tone: "", note: "", meter: null,
    trend: { source, key, format, percent: false }, ...(value === null ? {} : extra(value)),
  };
}

function percentRow(source, values, key, label) {
  const row = numberRow(source, values, key, label, (v) => `${formatNum(v)}%`, (v) => ({ meter: v, tone: meterTone(v) }));
  if (row) row.trend.percent = true;
  return row;
}

function textRow(label, value, tone = "", note = "") {
  return { label, value, tone, note, meter: null, trend: null };
}

function formatRate(value) {
  return `${value > 0 && value < 0.1 ? "<0.1" : formatNum(value)}/s`;
}

const downAboveZero = (note) => (value) => (value > 0 ? { tone: "down", note } : {});

function keyRow(iso, now) {
  const left = Date.parse(iso) - now;
  if (Number.isNaN(left)) return null;
  const days = Math.floor(left / 86400000);
  const value = left <= 0 ? "expired" : days === 1 ? "1 day left" : `${days} days left`;
  const date = iso.slice(0, 10);
  return textRow("Node key", value, left <= STATS_KEY_WINDOW_MS ? "down" : "", left <= 0 ? `on ${date}` : `expires ${date}`);
}

function nodeRows(node, now) {
  return [
    node.path ? textRow("Path from collector", node.path) : null,
    node.os ? textRow("OS", node.os) : null,
    node.key_expiry ? keyRow(node.key_expiry, now) : null,
    node.primary_routes?.length ? textRow("Primary routes", node.primary_routes.join(", ")) : null,
  ];
}

function hostRows(host, node) {
  const forwarding = host.ip_forwarding;
  return [
    percentRow("host", host, "cpu_percent", "CPU"),
    percentRow("host", host, "mem_percent", "Memory"),
    percentRow("host", host, "disk_percent", "Disk /"),
    percentRow("host", host, "conntrack_percent", "Connection table"),
    numberRow("host", host, "net_in_bps", "Network in", formatBits),
    numberRow("host", host, "net_out_bps", "Network out", formatBits),
    typeof host.uptime_secs === "number" ? textRow("Uptime", formatUptime(host.uptime_secs)) : null,
    typeof forwarding === "boolean"
      ? textRow("IP forwarding", forwarding ? "on" : "off", !forwarding && node?.primary_routes?.length ? "down" : "")
      : null,
  ];
}

function pathShares(shares) {
  return [["direct", "direct"], ["derp", "DERP"], ["peer_relay", "peer relay"]]
    .filter(([key]) => typeof shares?.[key] === "number")
    .map(([key, label]) => `${label} ${formatNum(shares[key])}%`)
    .join(", ");
}

function routesRow(ts) {
  const { advertised_routes: advertised, approved_routes: approved } = ts;
  if (typeof advertised !== "number") return null;
  if (typeof approved !== "number") return advertised > 0 ? textRow("Subnet routes", `${advertised} advertised`) : null;
  if (advertised === 0 && approved === 0) return null;
  return textRow("Subnet routes", `${approved} of ${advertised} approved`, advertised > approved ? "down" : "");
}

function tailscaleRows(ts) {
  const shares = pathShares(ts.path_percent);
  return [
    numberRow("tailscale", ts, "in_bps", "Traffic in", formatBits),
    numberRow("tailscale", ts, "out_bps", "Traffic out", formatBits),
    shares ? textRow("Traffic by path", shares) : null,
    numberRow("tailscale", ts, "acl_drops_per_sec", "ACL drops", formatRate, downAboveZero("packets refused by policy")),
    numberRow("tailscale", ts, "send_errors_per_sec", "Send errors", formatRate, downAboveZero("")),
    routesRow(ts),
    numberRow("tailscale", ts, "health_warnings", "Health warnings", formatNum, downAboveZero("run tailscale status on the node")),
  ];
}

// figureGroups lists a reading as Node, Host and Tailscale groups. A source
// that failed has an error in place of its rows.
function figureGroups(reading, now) {
  const { node, host, tailscale } = reading ?? {};
  const group = (title, values, rows) => {
    if (!values) return null;
    if (values.error) return { title, error: statsReason(title, values), rows: [] };
    return { title, error: "", rows: rows(values, node).filter(Boolean) };
  };
  return [
    group("Node", node, () => nodeRows(node, now)),
    group("Host", host, hostRows),
    group("Tailscale", tailscale, tailscaleRows),
  ].filter((g) => g && (g.error || g.rows.length > 0));
}

// attention is every emphasized figure with the group it came from, the most
// severe first.
function attention(groups) {
  const severity = (row) => (row.tone === "down" ? 0 : 1);
  return groups
    .flatMap((g) => g.rows.filter((row) => row.tone).map((row) => ({ ...row, from: g.title })))
    .sort((a, b) => severity(a) - severity(b));
}

function attentionFirst(groups) {
  const urgent = attention(groups);
  if (urgent.length === 0) return groups;
  const rest = groups.map((g) => ({ ...g, rows: g.rows.filter((row) => !row.tone) }));
  return [{ title: "Needs attention", error: "", rows: urgent }, ...rest.filter((g) => g.error || g.rows.length > 0)];
}

// trendSegments splits one figure's readings at every reading that lacks it,
// so a gap is drawn as a gap.
function trendSegments(readings, source, key) {
  const segments = [];
  let open = null;
  for (const reading of readings) {
    const value = reading[source]?.[key];
    if (typeof value !== "number") {
      open = null;
      continue;
    }
    if (!open) segments.push(open = []);
    open.push({ at: Date.parse(reading.at), value });
  }
  return segments;
}

const GAUGES = [["cpu_percent", "CPU"], ["mem_percent", "Mem"], ["disk_percent", "Disk"]];
const GAUGE_ROWS = ["CPU", "Memory", "Disk /"];

// summaryOf is what the list shows for one monitor without opening it. The
// reading's own time is the collector's clock, so a browser whose clock is
// wrong still judges a key's expiry correctly.
function summaryOf(runs, reading) {
  const host = reading?.host;
  const urgent = attention(figureGroups(reading, Date.parse(reading?.at))).filter((row) => !GAUGE_ROWS.includes(row.label));
  return {
    latency: runs?.ok ? formatMs(runs.latency_ms) : "",
    failing: Boolean(runs) && !runs.ok,
    passes: runs ? `${runs.passed}/${runs.total} passed` : "",
    missed: Boolean(runs) && runs.passed < runs.total,
    gauges: GAUGES.filter(([key]) => typeof host?.[key] === "number")
      .map(([key, label]) => ({ label, percent: host[key], tone: meterTone(host[key]) })),
    hostError: host?.error ? `node_exporter not ${host.error === "refused" ? "running" : "readable"}` : "",
    urgent: urgent.length === 0 ? null : {
      text: `${urgent[0].label}: ${urgent[0].value}${urgent.length > 1 ? ` (+${urgent.length - 1} more)` : ""}`,
      tone: urgent[0].tone,
    },
  };
}

const CHANGE_WORDS = {
  joined: "joined the tailnet", left: "left the tailnet", online: "came online", offline: "went offline",
};

function changeText(change) {
  const { kind, added = [], removed = [] } = change;
  const both = (gain, lose) => [
    added.length ? `${gain} ${added.join(", ")}` : "", removed.length ? `${lose} ${removed.join(", ")}` : "",
  ].filter(Boolean).join(" and ");
  if (kind === "routes") return both("started serving", "stopped serving");
  if (kind === "tags") return both("gained", "lost");
  if (kind === "router") return change.to ? `moved from router ${change.from} to ${change.to}` : `is no longer behind ${change.from}`;
  if (kind === "key") {
    if (!change.expires) return "turned node key expiry off";
    return change.expires <= change.at.slice(0, 10) ? `node key expired on ${change.expires}` : `node key now expires ${change.expires}`;
  }
  return CHANGE_WORDS[kind] ?? kind;
}

// A change counts as near a failure from 15 minutes before it to 2 minutes
// after: Tailscale can report a node offline later than a check notices.
const NEAR_BEFORE_MS = 15 * 60000;
const NEAR_AFTER_MS = 2 * 60000;

// leadMs is how long before the failure a change came, negative when it came
// after, or null when it is not near one.
function leadMs(change, downSince) {
  const lead = Date.parse(downSince) - Date.parse(change.at);
  return lead >= -NEAR_AFTER_MS && lead <= NEAR_BEFORE_MS ? lead : null;
}

function changeWhen(change, now, downSince) {
  const lead = leadMs(change, downSince);
  const secs = Math.round(Math.abs(lead) / 1000);
  const side = lead < 0 ? "after" : "before";
  const when = lead === null ? ago(change.at, now) : `${secs < 2 ? "just" : formatUptime(secs)} ${side} it went down`;
  return change.gap ? `${when}, or earlier` : when;
}

// closestChange is the one change nearest to a failure, which the page marks.
function closestChange(changes, downSince) {
  const distance = (change) => Math.abs(leadMs(change, downSince));
  return changes.filter((change) => leadMs(change, downSince) !== null)
    .reduce((best, change) => (best && distance(best) <= distance(change) ? best : change), null);
}
// --- end detail ---

function toned(tone, base = "num") {
  return tone ? `${base} tone-${tone}` : base;
}

function meter(percent, tone) {
  const fill = el("span", { class: tone ? `meter-fill meter-${tone}` : "meter-fill" });
  fill.style.setProperty("width", `${Math.max(2, Math.min(100, percent))}%`);
  return el("span", { class: "meter" }, fill);
}

// paintSummary fills one monitor's Stats cell in the list.
function paintSummary(node, runs, reading) {
  const view = summaryOf(runs, reading);
  const parts = [];
  if (runs) {
    parts.push(el("div", { class: "summary-line" },
      view.failing ? el("strong", { class: "tone-down", text: "Failing" }) : el("strong", { class: "num", text: view.latency }),
      el("span", { class: view.missed ? "num tone-down" : "num muted", text: view.passes })));
  }
  if (view.gauges.length > 0) {
    parts.push(el("div", { class: "gauges" }, ...view.gauges.map((gauge) => el("div", { class: "gauge" },
      el("span", { class: "gauge-label", text: gauge.label }),
      el("strong", { class: toned(gauge.tone), text: `${Math.round(gauge.percent)}%` }),
      meter(gauge.percent, gauge.tone)))));
  }
  if (view.hostError) parts.push(el("div", { class: "muted", text: view.hostError }));
  const ts = reading?.tailscale;
  if (typeof ts?.in_bps === "number" && typeof ts?.out_bps === "number") {
    parts.push(el("div", {
      class: "num muted", text: `↓ ${formatBits(ts.in_bps)}  ↑ ${formatBits(ts.out_bps)}`, title: "Tailscale traffic in and out",
    }));
  }
  if (view.urgent) parts.push(el("div", { class: toned(view.urgent.tone, ""), text: view.urgent.text }));
  node.replaceChildren(...parts);
}

function svg(tag, attrs) {
  const node = document.createElementNS(SVG, tag);
  for (const [key, value] of Object.entries(attrs)) node.setAttribute(key, value);
  return node;
}

function showTip(box, lines) {
  const tip = $("#tip");
  tip.replaceChildren(...lines.map((text, i) => el(i ? "span" : "strong", { text })));
  tip.hidden = false;
  const left = Math.min(box.left + box.width / 2 - tip.offsetWidth / 2, window.innerWidth - tip.offsetWidth - 8);
  tip.style.left = `${Math.max(8, left)}px`;
  tip.style.top = `${Math.max(8, box.top - tip.offsetHeight - 6)}px`;
}

// hideTip closes the tooltip and shows whatever arrived while it was open.
function hideTip() {
  $("#tip").hidden = true;
  if (!page.pending) return;
  page.pending = false;
  paintDetail();
}

// runBar is one run. A failure has no latency, so it is a full-height bar,
// split by a notch that marks it without color.
function runBar(run, x, step, height, slowest) {
  const group = svg("g", { class: run.ok ? "run" : "run run-fail" });
  group.append(svg("rect", { x, y: 0, width: step, height, class: "hit" }));
  const bar = (y, h) => group.append(svg("rect", { x: x + 1, y, width: step - 2, height: h, rx: 1.5, class: "bar-mark" }));
  if (run.ok) {
    const h = Math.max(2, ((run.latency_ms ?? 0) / slowest) * (height - 3));
    bar(height - 1 - h, h);
  } else {
    bar(2, 12);
    bar(19, height - 20);
  }
  return group;
}

function runChart(runs, now) {
  const [step, height] = [8, 32];
  const shown = runs.slice(-RUN_SLOTS);
  const slowest = Math.max(0.001, ...shown.filter((run) => run.ok).map((run) => run.latency_ms ?? 0));
  const chart = svg("svg", {
    class: "runs", width: RUN_SLOTS * step, height, role: "img",
    "aria-label": `Last ${shown.length} runs, ${shown.filter((run) => run.ok).length} passed`,
  });
  chart.append(svg("line", { x1: 0, x2: RUN_SLOTS * step, y1: height - 0.5, y2: height - 0.5, class: "axis" }));
  shown.forEach((run, i) => {
    const bar = runBar(run, (RUN_SLOTS - shown.length + i) * step, step, height, slowest);
    bar.addEventListener("pointerenter", () => {
      showTip(bar.getBoundingClientRect(), [run.ok ? formatMs(run.latency_ms) : "Failed", ago(run.at, now)]);
    });
    chart.append(bar);
  });
  chart.addEventListener("pointerleave", hideTip);
  return chart;
}

function trendChart(readings, { source, key, format, percent }, now) {
  const segments = trendSegments(readings, source, key);
  const points = segments.flat();
  if (points.length < 2) return el("span", { class: "muted", text: "collecting…" });
  const [width, height] = [160, 28];
  const first = points[0].at;
  const span = points.at(-1).at - first || 1;
  const peak = Math.max(...points.map((p) => p.value));
  const top = percent ? 100 : peak || 1;
  const x = (at) => 2 + ((at - first) / span) * (width - 4);
  const y = (value) => height - 3 - (Math.min(value, top) / top) * (height - 6);
  // A lone point between two gaps is a zero-length line, which round caps show.
  const line = (segment) => `M${segment.map((p) => `${x(p.at).toFixed(1)} ${y(p.value).toFixed(1)}`).join("L")}h0`;
  const chart = svg("svg", {
    class: "trend", width, height, role: "img",
    "aria-label": `Last ${Math.max(1, Math.round(span / 60000))} minutes, highest ${format(peak)}`,
  });
  const dot = svg("circle", { r: 4, class: "trend-dot", visibility: "hidden" });
  chart.append(
    svg("line", { x1: 0, x2: width, y1: height - 0.5, y2: height - 0.5, class: "axis" }),
    svg("path", { d: segments.map(line).join(""), class: "trend-line" }),
    dot,
  );
  chart.addEventListener("pointermove", (event) => {
    const box = chart.getBoundingClientRect();
    const at = event.clientX - box.left;
    const near = points.reduce((a, b) => (Math.abs(x(b.at) - at) < Math.abs(x(a.at) - at) ? b : a));
    dot.setAttribute("cx", x(near.at));
    dot.setAttribute("cy", y(near.value));
    dot.setAttribute("visibility", "visible");
    showTip(box, [format(near.value), ago(new Date(near.at).toISOString(), now)]);
  });
  chart.addEventListener("pointerleave", () => {
    dot.setAttribute("visibility", "hidden");
    hideTip();
  });
  return chart;
}

function table(id, headings, rows) {
  const head = el("tr", {}, ...headings.map((text) => el("th", { scope: "col", text })));
  return el("div", { class: "table-wrap" },
    el("table", { id, class: "detail-table" }, el("thead", {}, head), el("tbody", {}, ...rows)));
}

function note(...content) {
  return el("p", { class: "empty small-empty" }, ...content);
}

function checkRow(check, now) {
  const stats = runStats(check.runs);
  const { latest } = stats;
  const name = el("div", { class: "name" }, el("code", { class: "check-name-full", text: check.check }));
  if (check.error) name.append(el("span", { class: "check-fail", text: check.error }));
  const result = latest
    ? [el("span", { class: latest.ok ? "tone-up" : "tone-down", text: latest.ok ? "Passed" : "Failed" }),
      el("span", { class: "muted block", text: ago(latest.at, now) })]
    : [el("span", { class: "muted", text: "None in 30 min" })];
  return el("tr", {},
    cell("Check", name),
    cell("Last run", ...result),
    cell("Latency", el("strong", { class: "num", text: formatMs(latest?.latency_ms) })),
    cell("Median", el("span", { class: "num", text: formatMs(stats.median) })),
    cell("Low to high", el("span", { class: "num", text: stats.low === null ? "–" : `${formatMs(stats.low)} to ${formatMs(stats.high)}` })),
    cell("Passed", el("span", { class: stats.passed < stats.total ? "num tone-down" : "num", text: `${stats.passed} of ${stats.total}` })),
    cell("Recent runs", runChart(check.runs, now)));
}

function checkSection() {
  if (page.failed) return note("Recent runs are unavailable. Retrying every few seconds.");
  if (!page.history) return note("Loading…");
  const now = Date.parse(page.history.now);
  return table("detail-checks", ["Check", "Last run", "Latency", "Median", "Low to high", "Passed", `Last ${RUN_SLOTS} runs`],
    failingFirst(page.history.checks).map((check) => checkRow(check, now)));
}

function changeName({ monitor, node }) {
  const name = monitor === page.name ? el("strong", { text: monitor }) : el("a", { href: monitorHash(monitor), text: monitor });
  return node === monitor ? [name] : [name, el("span", { class: "muted block", text: node })];
}

function olderButton(count) {
  const button = el("button", { type: "button", text: `Show ${count} older` });
  button.addEventListener("click", () => {
    page.older = true;
    paintDetail();
  });
  return button;
}

// changeSection is empty when nothing changed, so a quiet monitor has no extra
// heading.
function changeSection() {
  const { changes = [], down_since: downSince, now } = page.changes ?? {};
  if (changes.length === 0) return [];
  const closest = closestChange(changes, downSince);
  const shown = page.older ? changes : changes.slice(0, CHANGE_ROWS);
  return [
    el("h3", { text: "Recent changes" }),
    el("p", { class: "hint", text: "What changed on the tailnet around this monitor in the last 24 hours. Not necessarily the reason for a failure." }),
    table("detail-changes", ["When", "Monitor", "Change"], shown.map((change) => el("tr", {},
      cell("When", el("span", { class: change === closest ? "tone-down" : "muted", text: changeWhen(change, Date.parse(now), downSince) })),
      cell("Monitor", ...changeName(change)),
      cell("Change", el("span", { text: changeText(change) }))))),
    ...(shown.length < changes.length ? [olderButton(changes.length - shown.length)] : []),
  ];
}

function figureRow(row, readings, now) {
  const value = el("div", { class: "figure" }, el("strong", { class: toned(row.tone), text: row.value }));
  if (row.meter !== null) value.append(meter(row.meter, row.tone));
  if (row.note) value.append(el("span", { class: "muted", text: row.note }));
  const label = [document.createTextNode(row.label)];
  if (row.from) label.push(el("span", { class: "muted block", text: row.from }));
  const seen = row.trend ? trendSegments(readings, row.trend.source, row.trend.key).flat().map((p) => p.value) : [];
  return el("tr", {},
    cell("Figure", ...label),
    cell("Now", value),
    cell("Highest", ...(seen.length ? [el("span", { class: "num", text: row.trend.format(Math.max(...seen)) })] : [])),
    cell("Trend", ...(row.trend ? [trendChart(readings, row.trend, now)] : [])));
}

function noSources(monitor) {
  const parent = app.monitors.find((m) => m.name === monitor.parent && hasStats(m));
  if (parent) return note("Machine figures are on ", el("a", { href: monitorHash(parent.name), text: parent.name }), ".");
  return note("This monitor has no stats sources. Add ", el("code", { text: "stats" }), " to it in the config file.");
}

function figureSection(monitor) {
  if (!hasStats(monitor)) return noSources(monitor);
  if (app.statsFailed) return note("Current figures are unavailable. Retrying every few seconds.");
  if (!app.stats) return note("Loading…");
  const reading = entryOf(app.stats, monitor.name);
  const now = Date.parse(page.history?.now ?? reading?.at);
  const readings = page.history?.stats ?? [];
  const groups = attentionFirst(figureGroups(reading, now));
  if (groups.length === 0) return note("Waiting for the first reading.");
  return table("detail-figures", ["Figure", "Now", "Highest", "Trend"], groups.flatMap((group) => [
    el("tr", { class: "group-row" }, el("th", { colspan: "4", scope: "rowgroup", text: group.title })),
    ...(group.error ? [el("tr", {}, el("td", { colspan: "4", class: "source-error", text: group.error }))] : []),
    ...group.rows.map((row) => figureRow(row, readings, now)),
  ]));
}

function monitorLinks(label, names) {
  return el("span", {}, `${label} `, ...names.flatMap((name, i) => [
    ...(i ? [", "] : []), el("a", { href: monitorHash(name), text: name }),
  ]));
}

function header(monitor) {
  const title = el("div", { class: "detail-title" }, el("h2", { text: monitor.name }), badge(monitor.state),
    ...degradedBadge(monitor));
  if (canWrite(app.me)) {
    const button = el("button", { type: "button", text: monitor.silence ? "End silence" : "Silence" });
    button.addEventListener("click", () => (monitor.silence ? page.actions.endSilence(monitor) : page.actions.silence(monitor)));
    title.append(button);
  }
  const failures = monitor.fail_threshold;
  const facts = el("p", { class: "facts" },
    el("span", { class: "mono", text: monitor.addr }),
    el("span", { text: `every ${monitor.interval}` }),
    el("span", { text: `down after ${failures} ${failures === 1 ? "failure" : "failures"}` }),
    el("span", { text: `alerts: ${routingText(monitor, app.routes)}` }));
  if (monitor.parent) facts.append(monitorLinks("behind", [monitor.parent]));
  if (monitor.dependents?.length) facts.append(monitorLinks("in front of", monitor.dependents));
  const parts = [title, facts, ...degradedNotes(monitor).map((text) => el("p", {}, text))];
  if (monitor.silence) parts.push(el("p", { class: "silence-note", text: silenceNote(monitor.silence, new Date()) }));
  return parts;
}

function detailBody(name) {
  const monitor = app.monitors.find((m) => m.name === name);
  if (monitor) {
    return [
      ...header(monitor),
      el("h3", { text: "Checks" }),
      el("p", { class: "hint", text: "Median, range and passes cover the last 30 minutes." }),
      checkSection(),
      el("h3", { text: "Machine" }),
      figureSection(monitor),
      ...changeSection(),
    ];
  }
  if (!app.signature) return [note("Loading…")];
  return [note(`No monitor is named ${name}. It may have been deleted, or be a subnet router that tail-watch found by itself. `,
    el("a", { href: "#monitors", text: "See all monitors" }), ".")];
}

// paintDetail draws the open monitor's page. It waits while a tooltip is open,
// because replacing the chart would close it.
function paintDetail() {
  const name = monitorFromHash(location.hash);
  if (!name) return;
  if (!$("#tip").hidden) {
    page.pending = true;
    return;
  }
  const root = $("#detail");
  if (page.name !== name) Object.assign(page, { name, history: null, changes: null, older: false, failed: false });
  repaint(root, () => {
    root.replaceChildren(...detailBody(name));
    root.dataset.name = name;
  });
}

// refreshHistory can overlap itself. An answer is dropped once a later request
// has been answered, but not merely sent, or a slow link would never show one.
async function refreshHistory() {
  const name = monitorFromHash(location.hash);
  if (!name) return;
  page.asked += 1;
  const { asked } = page;
  const get = (part) => api("GET", `/api/v1/targets/${encodeURIComponent(name)}/${part}`).catch(() => null);
  const [res, changes] = await Promise.all([get("history"), get("changes")]);
  if (monitorFromHash(location.hash) !== name || asked < page.answered) return;
  page.answered = asked;
  const ok = Boolean(res?.ok && res.data);
  Object.assign(page, { name, failed: !ok, history: ok ? res.data : null, changes: changes?.ok ? changes.data : page.changes });
}

function connectDetail(actions) {
  page.actions = actions;
}

export { connectDetail, hideTip, monitorFromHash, monitorHash, paintDetail, paintSummary, refreshHistory };
