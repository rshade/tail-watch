package main

import (
	"strings"
	"testing"
)

// TestUIStatsView runs the pure stats block of app.js under bun or node.
func TestUIStatsView(t *testing.T) {
	t.Parallel()
	const tail = `
const now = Date.parse("2026-06-01T00:00:00Z");
const problems = [];
function eq(name, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) problems.push({name, got, want});
}
function line(view, title) {
  return view.lines.find((item) => item.title === title) || {parts: []};
}
function shown(view, title) {
  return line(view, title).parts.map((part) => {
    const mark = part.emphasis ? "!" : "";
    const tone = part.tone ? ":" + part.tone : "";
    return part.text + mark + tone;
  }).join(" | ");
}
eq("has", hasStats({stats: ["node_exporter"]}), true);
eq("empty", hasStats({stats: []}), false);
eq("missing", hasStats({}), false);
eq("wait", statsView(null, now), {waiting: true, lines: []});
eq("bare", statsView({at: "x"}, now).waiting, true);
const cpu = statsView({host: {cpu_percent: 91, mem_percent: 75, disk_percent: 74.9, net_in_bps: null, net_out_bps: 0}}, now);
eq("meters", shown(cpu, "Host"), "CPU 91%:down | memory 75%:quiet | disk 74.9% | net in … | net out 0 bps");
eq("no-cpu", shown(cpu, "Host").includes("conntrack"), false);
const down = statsView({host: {error: "timeout"}, tailscale: {in_bps: 8, send_errors_per_sec: 0}}, now);
eq("timeout", shown(down, "Host").includes("timed out") && shown(down, "Host").includes("grant"), true);
eq("tailscale-still", shown(down, "Tailscale"), "in 8 bps | send errors 0/s");
const fwd = statsView({
  node: {os: "linux", path: "direct", primary_routes: ["10.20.0.0/16"]},
  host: {ip_forwarding: false},
}, now);
eq("forward-off", shown(fwd, "Host"), "IP forwarding off!");
const alone = statsView({host: {ip_forwarding: false}}, now);
eq("forward-plain", shown(alone, "Host"), "IP forwarding off");
const soon = Date.parse("2026-06-10T00:00:00Z");
eq("key-soon", shown(statsView({node: {key_expiry: "2026-06-10T00:00:00Z"}}, now), "Node").includes("key expires 2026-06-10!"), true);
eq("key-expired", shown(statsView({node: {key_expiry: "2020-01-01T00:00:00Z"}}, soon), "Node"), "key expired 2020-01-01!");
eq("key-later", shown(statsView({node: {key_expiry: "2027-01-01T00:00:00Z"}}, now), "Node"), "key expires 2027-01-01");
const ts = statsView({tailscale: {
  acl_drops_per_sec: 1.2,
  send_errors_per_sec: 0,
  health_warnings: 2,
  advertised_routes: 3,
  approved_routes: 2,
  path_percent: {direct: 80, derp: 20, peer_relay: 0},
}}, now);
eq("drops", shown(ts, "Tailscale"), "path direct 80% · derp 20% · peer relay 0% | ACL drops 1.2/s! | send errors 0/s | unapproved routes: 3 advertised, 2 approved! | health warnings 2!");
const rare = statsView({tailscale: {acl_drops_per_sec: 0.04}}, now);
eq("rare-drops", shown(rare, "Tailscale"), "ACL drops <0.1/s!");
const hostile = statsView({node: {path: "DERP <img src=x onerror=alert(1)>"}}, now);
eq("text", shown(hostile, "Node"), "path DERP <img src=x onerror=alert(1)>");
const http = statsView({host: {error: "http_status", detail: "HTTP 302"}}, now);
eq("http", shown(http, "Host").includes("unavailable") && shown(http, "Host").includes("HTTP 302"), true);
if (problems.length) {
  console.log(JSON.stringify(problems, null, 2));
  process.exitCode = 1;
}
`
	out := runAppJSBlock(t, "// --- stats:", "// --- end stats ---", tail)
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("stats view:\n%s", out)
	}
}
