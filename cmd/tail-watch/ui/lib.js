// What both the monitor list and the monitor page need. It imports nothing.

const $ = (selector, root = document) => root.querySelector(selector);
const $$ = (selector, root = document) => [...root.querySelectorAll(selector)];

const app = {
  monitors: [], routes: [], sinks: [], signature: "", editing: null, deleting: null, probeSave: null,
  lastOk: true, peers: [], pickedName: "", checks: [], routingGen: 0, routingTouched: false,
  previewGen: 0, previewTimer: 0, routeEditing: null, routeDeleting: null, me: null,
  silencing: null, stats: null, statsFailed: false, summary: null,
};

async function api(method, path, body) {
  const res = await fetch(path, {
    method,
    headers: { "Content-Type": "application/json" },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  let data = null;
  if (res.status !== 204) {
    try {
      data = await res.json();
    } catch {
      data = null;
    }
  }
  return { status: res.status, ok: res.ok, data };
}

function el(tag, props = {}, ...children) {
  const node = document.createElement(tag);
  for (const [key, value] of Object.entries(props)) {
    if (key === "class") node.className = value;
    else if (key === "text") node.textContent = value;
    else node.setAttribute(key, value);
  }
  for (const child of children) node.append(child);
  return node;
}

// entryOf looks a monitor up in a response keyed by name. A monitor may be
// called "constructor", which a plain lookup would find on every object.
function entryOf(byName, name) {
  return byName && Object.hasOwn(byName, name) ? byName[name] : undefined;
}

function badge(state) {
  const label = state || "UNKNOWN";
  return el("span", { class: `badge state-${label.toLowerCase()}`, text: label });
}

function degradedSummary(d) {
  if (!d) return "";
  if (d.reason === "path_relayed") {
    const from = d.previous_kind ? `${d.previous_kind} → ` : "";
    let to = d.path_kind || "relayed";
    if (d.derp_region) to += ` (${d.derp_region})`;
    return `Degraded: ${from}${to}`;
  }
  if (d.reason === "latency_spike") {
    if (d.latency_ms !== undefined && d.baseline_ms !== undefined) {
      return `Degraded: latency ${d.latency_ms} ms (baseline ${d.baseline_ms} ms)`;
    }
    return "Degraded: latency spike";
  }
  return `Degraded: ${d.reason}`;
}

function degradedBadge(monitor) {
  return monitor.degraded?.length ? [el("span", { class: "badge badge-degraded", text: "Degraded" })] : [];
}

function degradedNotes(monitor) {
  return (monitor.degraded ?? []).map((d) => el("span", { class: "degraded-note", text: degradedSummary(d) }));
}

function cell(label, ...children) {
  return el("td", { "data-label": label }, ...children);
}

function focusKey(node) {
  return `${node.tagName} ${node.getAttribute("href") ?? ""} ${node.textContent}`;
}

// repaint runs paint, which replaces what is inside root, and puts keyboard
// focus back on the same control of the same monitor. root, or each of its
// children, names its monitor in data-name.
function repaint(root, paint) {
  const active = document.activeElement;
  const owner = root.contains(active) ? active.closest("[data-name]")?.dataset.name : undefined;
  if (!owner) {
    paint();
    return;
  }
  const controls = () => {
    const scope = [root, ...root.children].find((node) => node.dataset.name === owner);
    return scope ? $$("a, button", scope) : [];
  };
  const index = controls().indexOf(active);
  const key = focusKey(active);
  paint();
  const after = controls();
  (after.find((node) => focusKey(node) === key) ?? after[index])?.focus({ preventScroll: true });
}

// --- role: pure, no DOM; ui_role_test.go runs this block ---
function canWrite(me) {
  if (!me) return false;
  if (me.authorization === false) return true;
  return me.role === "editor";
}

function roleLabel(me) {
  if (!me) return "";
  const who = me.user || me.node || "";
  if (!me.role) return who;
  return who ? `${who} · ${me.role}` : me.role;
}

function blockedMessage(me) {
  if (me && me.identified === false) {
    return "tail-watch could not identify you. Open it through its Tailscale Service address, not the collector's IP and port.";
  }
  return "The tailnet policy has not granted this user a role.";
}

function denialMessage(status, body) {
  if (status !== 403) return "";
  const errors = body && Array.isArray(body.errors) ? body.errors : [];
  if (errors.length > 0) return errors.join(" ");
  return "The tailnet policy refused this request.";
}
// --- end role ---

// --- stats: pure, no DOM; ui_stats_test.go runs this block ---
const STATS_METER_QUIET = 75;
const STATS_METER_DOWN = 90;
const STATS_KEY_WINDOW_MS = 14 * 24 * 60 * 60 * 1000;
const STATS_REASONS = {
  timeout: "timed out. Check the tailnet policy grant for this port.",
  unreachable: "the host could not be reached.",
  unresolved: "the name did not resolve.",
  not_tailscale: "the address is not a Tailscale IP.",
  http_status: "The exporter returned an HTTP error.",
  too_large: "the response was too large to read.",
  not_metrics: "the response was not Prometheus metrics from this exporter.",
};

// Nothing listens on a refused port, and the fix depends on what should.
const STATS_REFUSED = {
  Host: "nothing is listening. Install or start node_exporter on this machine.",
  Tailscale: "nothing is listening. Run tailscale set --webclient on this machine.",
};

function hasStats(monitor) {
  return Boolean(monitor && Array.isArray(monitor.stats) && monitor.stats.length > 0);
}

function formatNum(n) {
  if (typeof n !== "number" || !Number.isFinite(n)) return "";
  const text = (Math.round(n * 10) / 10).toFixed(1);
  return text.endsWith(".0") ? text.slice(0, -2) : text;
}

function meterTone(pct) {
  if (typeof pct !== "number") return "";
  if (pct >= STATS_METER_DOWN) return "down";
  if (pct >= STATS_METER_QUIET) return "quiet";
  return "";
}

function formatBits(n) {
  const abs = Math.abs(n);
  if (abs >= 1e9) return `${formatNum(n / 1e9)} Gbps`;
  if (abs >= 1e6) return `${formatNum(n / 1e6)} Mbps`;
  if (abs >= 1e3) return `${formatNum(n / 1e3)} kbps`;
  return `${formatNum(n)} bps`;
}

function formatUptime(secs) {
  const s = Math.max(0, Math.floor(secs));
  const days = Math.floor(s / 86400);
  const hours = Math.floor((s % 86400) / 3600);
  const minutes = Math.floor((s % 3600) / 60);
  if (days > 0) return `${days}d ${hours}h`;
  if (hours > 0) return `${hours}h ${minutes}m`;
  if (minutes > 0) return `${minutes}m`;
  return `${s}s`;
}

function statsReason(title, fail) {
  const code = fail && fail.error;
  let why = STATS_REASONS[code] || "it could not be read.";
  if (code === "refused") why = STATS_REFUSED[title] || why;
  if (code === "http_status" && fail.detail) why = `${fail.detail}. ${why}`;
  return `${title} unavailable: ${why}`;
}
// --- end stats ---

// --- route form: pure, no DOM; ui_routes_test.go runs this block ---

// routeOptionLabel is the text of one Routes option: name, severity, sinks.
function routeOptionLabel(route) {
  const sinks = Array.isArray(route.sinks) ? route.sinks.join(", ") : "";
  return [route.name, route.severity, sinks].filter((part) => part).join(" · ");
}

// reasonWords is the phrase shown for a preview drop or an unknown row.
function reasonWords(reason) {
  switch (reason) {
    case "not_in_route":
      return "not in route";
    case "events":
      return "filtered by event";
    case "min_severity":
      return "below this sink's minimum severity";
    case "match.sites":
      return "filtered by site";
    case "match.targets":
      return "filtered by target";
    case "match.tags":
      return "filtered by tag";
    case "missing_sink":
      return "missing from the config";
    default:
      return reason || "";
  }
}

// previewWords is one sink's fate in the preview.
function previewWords(row) {
  if (row.outcome === "sent") return "sent";
  const words = reasonWords(row.reason);
  if (row.outcome === "unknown") return words ? `unknown, ${words}` : "unknown";
  return words || "dropped";
}

// downNotifiesNoOne is true when no sink would receive target.down, including
// a route that names no sinks. An unknown row is not a drop.
function downNotifiesNoOne(sinks) {
  const list = Array.isArray(sinks) ? sinks : [];
  return list.every((row) => row.outcome === "dropped");
}

// routingChoice is the select value for a stored monitor. A new monitor, and
// one with neither key, is unrouted page.
function routingChoice(def) {
  if (def && def.route) return `route:${def.route}`;
  const severity = def && def.severity ? def.severity : "page";
  return `severity:${severity}`;
}

// routingPayload is the definition fragment for a select value. A route sends
// no severity, and an unrouted choice sends no route.
function routingPayload(value) {
  if (typeof value === "string" && value.startsWith("route:")) {
    return { route: value.slice("route:".length) };
  }
  const severity = typeof value === "string" && value.startsWith("severity:")
    ? value.slice("severity:".length)
    : "page";
  return { severity: severity === "" ? "page" : severity };
}

// routingText is the Routing column: the route and its current severity, or
// the monitor's own severity when it is not on a route.
function routingText(monitor, routes) {
  const route = monitor && monitor.route ? monitor.route : "";
  if (!route) return `${(monitor && monitor.severity) || "page"} · all sinks`;
  const found = (Array.isArray(routes) ? routes : []).find((item) => item.name === route);
  const severity = (found && found.severity) || (monitor && monitor.severity) || "";
  return severity ? `${route} · ${severity}` : route;
}

// --- end route form ---

// --- silence: pure, no DOM; ui_silences_test.go runs this block ---
function silenceNote(silence, now) {
  const end = new Date(silence.ends_at);
  const at = new Date(now);
  const pad = (n) => String(n).padStart(2, "0");
  const clock = `${pad(end.getHours())}:${pad(end.getMinutes())}`;
  const sameDay = end.getFullYear() === at.getFullYear()
    && end.getMonth() === at.getMonth()
    && end.getDate() === at.getDate();
  const when = sameDay ? clock : `${end.getFullYear()}-${pad(end.getMonth() + 1)}-${pad(end.getDate())} ${clock}`;
  const who = silence.created_by ? silence.created_by : "unknown";
  return `Silenced until ${when} by ${who}: ${silence.reason}`;
}

function silencePayload(target, duration, reason) {
  return { target, reason, duration };
}
// --- end silence ---

export {
  $, $$, STATS_KEY_WINDOW_MS, api, app, badge, blockedMessage, canWrite, cell, degradedBadge, degradedNotes,
  denialMessage, downNotifiesNoOne, el, entryOf, formatBits, formatNum, formatUptime, hasStats, meterTone, previewWords, repaint, roleLabel,
  routeOptionLabel, routingChoice, routingPayload, routingText, silenceNote, silencePayload, statsReason,
};
