package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// TestUIDetailBlock runs the pure block of detail.js, on top of the stats
// block of lib.js it uses, under bun or node.
func TestUIDetailBlock(t *testing.T) {
	t.Parallel()
	const cases = `
const now = Date.parse("2026-06-01T00:00:00Z");
eq("hashes", ["", "#", "#monitors", "#routes", "#monitor/", "#nyc-nas", "#monitor/nyc-nas", "#monitor/routes", "#%"].map(monitorFromHash),
  ["", "", "", "", "", "nyc-nas", "nyc-nas", "routes", ""]);
eq("round trip", monitorFromHash(monitorHash("a.b_c-1")), "a.b_c-1");
eq("median", [median([9, 1, 5]), median([10, 9, 2, 1]), median([])], [5, 5.5, null]);
eq("ms", [undefined, 0.0004, 0.25, 1.24, 9, 47.6, 1500].map(formatMs), ["–", "1 µs", "250 µs", "1.2 ms", "9 ms", "48 ms", "1.5 s"]);
eq("ago", ["2026-05-31T23:59:50Z", "2026-05-31T23:59:59Z", "2026-05-31T23:00:00Z", undefined].map((at) => ago(at, now)),
  ["10s ago", "just now", "1h 0m ago", ""]);

const pass = (latency_ms) => ({ok: true, latency_ms});
const mixed = runStats([pass(9), pass(1), {ok: false}, pass(5)]);
eq("run stats", [mixed.median, mixed.low, mixed.high, mixed.passed, mixed.total], [5, 1, 9, 3, 4]);
eq("no runs", runStats([]), {latest: null, passed: 0, total: 0, median: null, low: null, high: null});
eq("failing first", failingFirst([{check: "a", runs: [pass(1)]}, {check: "b", runs: []}, {check: "c", runs: [pass(1), {ok: false}]}]).map((c) => c.check),
  ["c", "a", "b"]);

const shown = (groups) => groups.map((g) => g.title + ": " + (g.error ? "error" : g.rows.map((row) =>
  (row.from ? row.from + "/" : "") + row.label + "=" + row.value + (row.tone ? "!" + row.tone : "")).join(" | ")));
const view = (reading) => shown(attentionFirst(figureGroups(reading, now)));
eq("nothing", view(null), []);
eq("waiting", view({at: "x"}), []);
eq("calm", view({node: {os: "linux", path: "DERP nyc", primary_routes: []}, host: {cpu_percent: null, disk_percent: 74}}),
  ["Node: Path from collector=DERP nyc | OS=linux", "Host: CPU=… | Disk /=74%"]);
eq("disk", view({host: {mem_percent: 80, disk_percent: 93, uptime_secs: 60}}),
  ["Needs attention: Host/Disk /=93%!down | Host/Memory=80%!quiet", "Host: Uptime=1m"]);
eq("emptied group", view({host: {disk_percent: 93}}), ["Needs attention: Host/Disk /=93%!down"]);
eq("one source failed", view({host: {error: "timeout"}, tailscale: {in_bps: 8, send_errors_per_sec: 0}}),
  ["Host: error", "Tailscale: Traffic in=8 bps | Send errors=0/s"]);
eq("router", view({node: {primary_routes: ["10.20.0.0/16"]}, host: {ip_forwarding: false}}),
  ["Needs attention: Host/IP forwarding=off!down", "Node: Primary routes=10.20.0.0/16"]);
eq("not a router", view({host: {ip_forwarding: false}, tailscale: {advertised_routes: 0, approved_routes: 0, out_bps: 0}}),
  ["Host: IP forwarding=off", "Tailscale: Traffic out=0 bps"]);
eq("tailscale", view({tailscale: {acl_drops_per_sec: 0.04, send_errors_per_sec: 0, health_warnings: 2, advertised_routes: 3,
  approved_routes: 2, path_percent: {direct: 80, derp: 20, peer_relay: 0}}}),
  ["Needs attention: Tailscale/ACL drops=<0.1/s!down | Tailscale/Subnet routes=2 of 3 approved!down | Tailscale/Health warnings=2!down",
    "Tailscale: Traffic by path=direct 80%, DERP 20%, peer relay 0% | Send errors=0/s"]);
eq("keys", ["2026-06-02T12:00:00Z", "2026-06-15T00:00:00Z", "2026-07-01T00:00:00Z", "2020-01-01T00:00:00Z"].map((key_expiry) => view({node: {key_expiry}})[0]),
  ["Needs attention: Node/Node key=1 day left!down", "Needs attention: Node/Node key=14 days left!down", "Node: Node key=30 days left",
    "Needs attention: Node/Node key=expired!down"]);

const at = (s) => new Date(now + s * 1000).toISOString();
const readings = [{at: at(0), host: {cpu_percent: 1}}, {at: at(15), host: {cpu_percent: 2}}, {at: at(30)}, {at: at(45), tailscale: {in_bps: 1}}, {at: at(60), host: {cpu_percent: 0}}];
eq("gap", trendSegments(readings, "host", "cpu_percent").map((s) => s.map((p) => p.value)), [[1, 2], [0]]);
eq("no readings", trendSegments([], "host", "cpu_percent"), []);

const change = (kind, more = {}) => ({at: at(-90), node: "nyc-router", kind, ...more});
eq("change words", Object.values(wording).map(changeText), Object.keys(wording));
eq("change when", [changeWhen(change("offline"), now), changeWhen(change("offline"), now, at(0)), changeWhen(change("offline"), now, at(-100)),
  changeWhen(change("offline", {gap: true}), now)], ["1m ago", "1m before it went down", "10s after it went down", "1m ago, or earlier"]);
eq("not near", changeWhen(change("offline"), now, at(-500)), "1m ago");
const near = [change("online", {at: at(20)}), change("offline"), change("left", {at: at(-200)})];
eq("closest", [closestChange(near, at(0))?.kind, closestChange(near, at(-95))?.kind, closestChange(near, at(9000)), closestChange(near)], ["online", "offline", null, null]);

const list = summaryOf;
const quiet = list({ok: true, latency_ms: 1.5, passed: 60, total: 60}, undefined);
eq("no stats", [quiet.latency, quiet.passes, quiet.missed, quiet.gauges, quiet.hostError, quiet.urgent], ["1.5 ms", "60/60 passed", false, [], "", null]);
const busy = list({ok: false, latency_ms: 2, passed: 1, total: 2}, {host: {cpu_percent: 2, mem_percent: 30, disk_percent: 95, conntrack_percent: 80}, tailscale: {health_warnings: 1}});
eq("busy", [busy.failing, busy.latency, busy.gauges.map((g) => g.label + g.percent + g.tone), busy.urgent],
  [true, "", ["CPU2", "Mem30", "Disk95down"], {text: "Health warnings: 1 (+1 more)", tone: "down"}]);
const keyed = (at) => list(null, {at, node: {key_expiry: "2026-06-20T00:00:00Z"}}).urgent?.text ?? "";
eq("key by the collector's clock", ["2026-06-01T00:00:00Z", "2026-06-10T00:00:00Z", "2026-07-01T00:00:00Z"].map(keyed),
  ["", "Node key: 10 days left", "Node key: expired"]);
eq("exporter", ["refused", "timeout"].map((error) => list(null, {host: {error}}).hostError), ["node_exporter not running", "node_exporter not readable"]);
`
	wording, err := json.Marshal(changeWording())
	if err != nil {
		t.Fatal(err)
	}
	src := "const wording = " + string(
		wording,
	) + ";\n" + statsJS(
		t,
	) + jsBlock(
		t,
		"ui/detail.js",
		"// --- detail:",
		"// --- end detail ---",
	)
	out := runJS(t, jsProblems+src+cases+jsReport)
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("detail block:\n%s", out)
	}
}

// TestNearLimitsAgree keeps an alert and the monitor page on the same limits.
func TestNearLimitsAgree(t *testing.T) {
	t.Parallel()
	src := jsBlock(t, "ui/detail.js", "const NEAR_BEFORE_MS", "// leadMs is")
	out := runJS(t, src+"console.log(JSON.stringify([NEAR_BEFORE_MS, NEAR_AFTER_MS]));")
	want := fmt.Sprintf("[%d,%d]", changesNearby.Milliseconds(), changesLate.Milliseconds())
	if got := strings.TrimSpace(string(out)); got != want {
		t.Errorf("the page has %s, the alert %s", got, want)
	}
}
