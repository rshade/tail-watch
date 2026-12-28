package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestLiveStackDemoConfig loads the demo config scripts/live-stack.sh up
// writes, with fixture addresses filled in. The demo exists to exercise every
// feature, so a new check kind fails here until the demo uses it, and so does
// a missing stats source.
func TestLiveStackDemoConfig(t *testing.T) {
	t.Parallel()
	tmpl, err := os.ReadFile(filepath.Join("testdata", "live-stack-demo.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	script, err := os.ReadFile(filepath.Join(repoRoot(t), "scripts", "live-stack.sh"))
	if err != nil {
		t.Fatal(err)
	}
	placeholders := []string{"@LAN_IP@", "@HTTP_IP@", "@TCP_IP@", "@LAN_FQDN@"}
	var pairs []string
	for i, p := range placeholders {
		if !strings.Contains(string(script), "s/"+p+"/") {
			t.Errorf("scripts/live-stack.sh does not fill in %s", p)
		}
		pairs = append(pairs, p, fmt.Sprintf("100.64.0.%d", i+1))
	}
	src := strings.NewReplacer(pairs...).Replace(string(tmpl))
	if strings.Contains(src, "@") {
		t.Fatalf("the template has a placeholder that live-stack.sh does not fill in:\n%s", src)
	}

	cfg, err := parseConfig([]byte(src))
	if err != nil {
		t.Fatalf("demo config: %v", err)
	}
	used := map[string]bool{}
	var parent, route bool
	for _, tg := range cfg.Targets {
		parent = parent || tg.Parent != ""
		route = route || tg.Route != ""
		for _, c := range tg.Checks {
			used[c.Kind()] = true
		}
	}
	for _, kind := range knownCheckKinds() {
		if !used[kind] {
			t.Errorf("no demo target uses a %s check", kind)
		}
	}
	nodeExporter, tailscaleStats := demoStatsSources(t, cfg.Targets)
	if !nodeExporter || !tailscaleStats {
		t.Errorf("demo config stats: node_exporter=%v tailscale=%v", nodeExporter, tailscaleStats)
	}
	if !parent || !route || !cfg.Collector.UI || cfg.Heartbeat == nil || len(cfg.Sinks) == 0 {
		t.Errorf("demo config lost a feature: parent=%v route=%v ui=%v heartbeat=%v sinks=%d",
			parent, route, cfg.Collector.UI, cfg.Heartbeat != nil, len(cfg.Sinks))
	}
}

func demoStatsSources(t *testing.T, targets []Target) (bool, bool) {
	t.Helper()
	var nodeExporter, tailscaleStats bool
	for _, tg := range targets {
		for _, src := range tg.Stats {
			switch src.Kind {
			case statsNodeExporter:
				nodeExporter = true
			case statsTailscale:
				tailscaleStats = true
			default:
				t.Errorf("demo target %s has unknown stats source %q", tg.Name, src.Kind)
			}
		}
	}
	return nodeExporter, tailscaleStats
}
