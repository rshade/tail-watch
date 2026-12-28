package main

import (
	"strings"
	"testing"
)

const jsProblems = `
const problems = [];
function eq(name, got, want) {
  if (JSON.stringify(got) !== JSON.stringify(want)) problems.push({name, got, want});
}
`

const jsReport = `
if (problems.length) {
  console.log(JSON.stringify(problems, null, 2));
  process.exitCode = 1;
}
`

func statsJS(t *testing.T) string {
	t.Helper()
	return jsBlock(t, "ui/lib.js", "// --- stats:", "// --- end stats ---")
}

// TestUIStatsHelpers runs the pure stats block of lib.js under bun or node.
func TestUIStatsHelpers(t *testing.T) {
	t.Parallel()
	const cases = `
eq("has", hasStats({stats: ["node_exporter"]}), true);
eq("empty", hasStats({stats: []}), false);
eq("missing", hasStats({}), false);
eq("tones", [74.9, 75, 89.9, 90].map(meterTone), ["", "quiet", "quiet", "down"]);
eq("bits", [0, 999, 1500, 2.5e6, 3e9].map(formatBits), ["0 bps", "999 bps", "1.5 kbps", "2.5 Mbps", "3 Gbps"]);
eq("uptime", [5, 60, 3660, 90000].map(formatUptime), ["5s", "1m", "1h 1m", "1d 1h"]);
const host = statsReason("Host", {error: "refused"});
eq("host refused", [host.includes("node_exporter"), host.includes("webclient")], [true, false]);
const ts = statsReason("Tailscale", {error: "refused"});
eq("tailscale refused", [ts.includes("tailscale set --webclient"), ts.includes("node_exporter")], [true, false]);
eq("timeout", statsReason("Host", {error: "timeout"}).includes("grant"), true);
eq("status", statsReason("Host", {error: "http_status", detail: "HTTP 302"}).includes("HTTP 302"), true);
eq("unknown", statsReason("Host", {error: "new"}), "Host unavailable: it could not be read.");
`
	out := runJS(t, jsProblems+statsJS(t)+cases+jsReport)
	if strings.TrimSpace(string(out)) != "" {
		t.Fatalf("stats helpers:\n%s", out)
	}
}
