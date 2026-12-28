package main

import (
	"encoding/json"
	"math"
	"net/netip"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/types/key"
	"tailscale.com/types/views"
)

func mustScrape(t *testing.T, body string, at time.Time) scrape {
	t.Helper()
	got, err := parseExposition(strings.NewReader(body), at)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func near(t *testing.T, got any, want float64) {
	t.Helper()
	value, ok := got.(float64)
	if !ok || math.Abs(value-want) > 0.001 {
		t.Fatalf("got %#v, want %v", got, want)
	}
}

func TestParseExposition(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_700_000_000, 0)
	got := mustScrape(t, `
# TYPE node_memory_MemTotal_bytes gauge
node_memory_MemTotal_bytes 1000
`, at)
	if !got.at.Equal(at) || !got.families[metricMemTotal] {
		t.Fatalf("scrape %+v", got.families)
	}
	if _, err := parseExposition(strings.NewReader("???\n"), at); err == nil {
		t.Fatal("expected parse error")
	}
	empty := mustScrape(t, "# just a comment\n", at)
	if len(empty.families) != 0 {
		t.Fatalf("families %v", empty.families)
	}
}

func TestHostFigures(t *testing.T) {
	t.Parallel()
	start := time.Unix(1_700_000_000, 0)
	later := start.Add(10 * time.Second)
	prevBody := `
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle"} 100
node_cpu_seconds_total{cpu="0",mode="user"} 10
node_cpu_seconds_total{cpu="0",mode="iowait"} 5
node_cpu_seconds_total{cpu="0",mode="nice"} 1
# TYPE node_memory_MemTotal_bytes gauge
node_memory_MemTotal_bytes 1000
# TYPE node_memory_MemAvailable_bytes gauge
node_memory_MemAvailable_bytes 250
# TYPE node_filesystem_size_bytes gauge
node_filesystem_size_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 100
node_filesystem_size_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 1000
node_filesystem_size_bytes{device="overlay",fstype="overlay",mountpoint="/"} 2000
node_filesystem_size_bytes{device="/dev/sdb",fstype="ext4",mountpoint="/home"} 9000
# TYPE node_filesystem_avail_bytes gauge
node_filesystem_avail_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 50
node_filesystem_avail_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 750
node_filesystem_avail_bytes{device="overlay",fstype="overlay",mountpoint="/"} 1000
node_filesystem_avail_bytes{device="/dev/sdb",fstype="ext4",mountpoint="/home"} 1000
# TYPE node_boot_time_seconds gauge
node_boot_time_seconds 1000
# TYPE node_time_seconds gauge
node_time_seconds 4661
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="eth0"} 1000
node_network_receive_bytes_total{device="eth1"} 1000
node_network_receive_bytes_total{device="lo"} 50000
node_network_receive_bytes_total{device="tailscale0"} 50000
node_network_receive_bytes_total{device="docker0"} 50000
node_network_receive_bytes_total{device="veth123"} 50000
node_network_receive_bytes_total{device="br-lan"} 50000
# TYPE node_network_transmit_bytes_total counter
node_network_transmit_bytes_total{device="eth0"} 500
# TYPE node_netstat_Ip_Forwarding gauge
node_netstat_Ip_Forwarding 1
# TYPE node_nf_conntrack_entries gauge
node_nf_conntrack_entries 50
# TYPE node_nf_conntrack_entries_limit gauge
node_nf_conntrack_entries_limit 200
`
	curBody := `
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="idle"} 150
node_cpu_seconds_total{cpu="0",mode="user"} 30
node_cpu_seconds_total{cpu="0",mode="iowait"} 10
node_cpu_seconds_total{cpu="0",mode="nice"} 6
node_cpu_seconds_total{cpu="0",mode="irq"} 1000
# TYPE node_memory_MemTotal_bytes gauge
node_memory_MemTotal_bytes 1000
# TYPE node_memory_MemAvailable_bytes gauge
node_memory_MemAvailable_bytes 250
# TYPE node_filesystem_size_bytes gauge
node_filesystem_size_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 100
node_filesystem_size_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 1000
node_filesystem_size_bytes{device="overlay",fstype="overlay",mountpoint="/"} 2000
# TYPE node_filesystem_avail_bytes gauge
node_filesystem_avail_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 50
node_filesystem_avail_bytes{device="/dev/sda1",fstype="ext4",mountpoint="/"} 750
node_filesystem_avail_bytes{device="overlay",fstype="overlay",mountpoint="/"} 1000
# TYPE node_boot_time_seconds gauge
node_boot_time_seconds 1000
# TYPE node_time_seconds gauge
node_time_seconds 4661
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="eth0"} 2000
node_network_receive_bytes_total{device="eth1"} 1000
node_network_receive_bytes_total{device="lo"} 90000
node_network_receive_bytes_total{device="tailscale0"} 90000
node_network_receive_bytes_total{device="docker0"} 90000
node_network_receive_bytes_total{device="veth123"} 90000
node_network_receive_bytes_total{device="br-lan"} 90000
# TYPE node_network_transmit_bytes_total counter
node_network_transmit_bytes_total{device="eth0"} 1500
# TYPE node_netstat_Ip_Forwarding gauge
node_netstat_Ip_Forwarding 1
# TYPE node_nf_conntrack_entries gauge
node_nf_conntrack_entries 50
# TYPE node_nf_conntrack_entries_limit gauge
node_nf_conntrack_entries_limit 200
`
	prev := mustScrape(t, prevBody, start)
	cur := mustScrape(t, curBody, later)
	host := deriveHost(&prev, cur)

	// Paired CPU: idle +50, user +20, iowait +5, nice +5. irq is new.
	// Busy is user+nice = 25 of total 80.
	near(t, host["cpu_percent"], 31.25)
	near(t, host["mem_percent"], 75)
	// overlay is the largest mount of / after rootfs is dropped.
	near(t, host["disk_percent"], 50)
	near(t, host["uptime_secs"], 3661)
	// eth0 +1000 bytes and eth1 +0 over 10s. The rest are skipped.
	near(t, host["net_in_bps"], 800)
	near(t, host["net_out_bps"], 800)
	if host["ip_forwarding"] != true {
		t.Fatalf("forwarding %#v", host["ip_forwarding"])
	}
	near(t, host["conntrack_percent"], 25)
}

func TestHostRatesAbsentUntilKnown(t *testing.T) {
	t.Parallel()
	at := time.Unix(1_700_000_000, 0)
	body := `
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="user"} 10
# TYPE node_memory_MemTotal_bytes gauge
node_memory_MemTotal_bytes 1000
# TYPE node_memory_MemAvailable_bytes gauge
node_memory_MemAvailable_bytes 400
# TYPE node_boot_time_seconds gauge
node_boot_time_seconds 1000
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="lo"} 10
# TYPE node_netstat_Ip_Forwarding gauge
node_netstat_Ip_Forwarding 2
`
	cur := mustScrape(t, body, at)
	host := deriveHost(nil, cur)
	if host["cpu_percent"] != nil {
		t.Fatalf("cpu %#v, want null", host["cpu_percent"])
	}
	if host["net_in_bps"] != nil {
		t.Fatalf("net %#v, want null", host["net_in_bps"])
	}
	near(t, host["mem_percent"], 60)
	if host["ip_forwarding"] != false {
		t.Fatalf("forwarding %#v", host["ip_forwarding"])
	}
	if _, missing := host["conntrack_percent"]; missing {
		t.Fatal("conntrack present without metrics")
	}
	if _, missing := host["disk_percent"]; missing {
		t.Fatal("disk present without metrics")
	}
	// No node_time_seconds: uptime is the reading time minus boot.
	near(t, host["uptime_secs"], float64(at.Unix())-1000)

	reset := mustScrape(t, `
# TYPE node_cpu_seconds_total counter
node_cpu_seconds_total{cpu="0",mode="user"} 1
# TYPE node_memory_MemTotal_bytes gauge
node_memory_MemTotal_bytes 1000
# TYPE node_memory_MemAvailable_bytes gauge
node_memory_MemAvailable_bytes 400
`, at.Add(10*time.Second))
	again := deriveHost(&cur, reset)
	if _, missing := again["cpu_percent"]; missing {
		t.Fatalf("reset cpu %#v", again["cpu_percent"])
	}
	near(t, again["mem_percent"], 60)

	onlyLo := mustScrape(t, `
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="lo"} 20
`, at.Add(10*time.Second))
	net := deriveHost(&cur, onlyLo)
	near(t, net["net_in_bps"], 0)

	rootOnly := mustScrape(t, `
# TYPE node_filesystem_size_bytes gauge
node_filesystem_size_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 100
# TYPE node_filesystem_avail_bytes gauge
node_filesystem_avail_bytes{device="rootfs",fstype="rootfs",mountpoint="/"} 40
`, at)
	disk := deriveHost(nil, rootOnly)
	near(t, disk["disk_percent"], 60)

	raw, err := json.Marshal(host)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"cpu_percent":null`) || strings.Contains(string(raw), "conntrack_percent") {
		t.Fatalf("json %s", raw)
	}
}

func TestHostRateAbsentWhenInterfacesReplaced(t *testing.T) {
	t.Parallel()
	start := time.Unix(1_700_000_000, 0)
	prev := mustScrape(t, `
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="eth0"} 100
`, start)
	cur := mustScrape(t, `
# TYPE node_network_receive_bytes_total counter
node_network_receive_bytes_total{device="eth1"} 5000
`, start.Add(10*time.Second))
	if value, found := deriveHost(&prev, cur)["net_in_bps"]; found {
		t.Fatalf("net_in_bps %#v with no comparable counter", value)
	}
}

func TestTailscaleFigures(t *testing.T) {
	t.Parallel()
	start := time.Unix(1_700_000_000, 0)
	later := start.Add(10 * time.Second)
	prevBody := `
# TYPE tailscaled_inbound_bytes_total counter
tailscaled_inbound_bytes_total{path="direct_ipv4"} 100
tailscaled_inbound_bytes_total{path="direct_ipv6"} 0
tailscaled_inbound_bytes_total{path="derp"} 0
tailscaled_inbound_bytes_total{path="peer_relay_ipv4"} 0
tailscaled_inbound_bytes_total{path="peer_relay_ipv6"} 0
tailscaled_inbound_bytes_total{path="unknown"} 50
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="direct_ipv4"} 0
tailscaled_outbound_bytes_total{path="derp"} 1000
# TYPE tailscaled_inbound_dropped_packets_total counter
tailscaled_inbound_dropped_packets_total{reason="acl"} 5
tailscaled_inbound_dropped_packets_total{reason="multicast"} 100
# TYPE tailscaled_outbound_dropped_packets_total counter
tailscaled_outbound_dropped_packets_total{reason="multicast"} 80
# TYPE tailscaled_advertised_routes gauge
tailscaled_advertised_routes 3
# TYPE tailscaled_approved_routes gauge
tailscaled_approved_routes 2
# TYPE tailscaled_health_messages gauge
tailscaled_health_messages{type="warning"} 4
`
	curBody := `
# TYPE tailscaled_inbound_bytes_total counter
tailscaled_inbound_bytes_total{path="direct_ipv4"} 600
tailscaled_inbound_bytes_total{path="direct_ipv6"} 0
tailscaled_inbound_bytes_total{path="derp"} 200
tailscaled_inbound_bytes_total{path="peer_relay_ipv4"} 200
tailscaled_inbound_bytes_total{path="peer_relay_ipv6"} 0
tailscaled_inbound_bytes_total{path="unknown"} 50
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="direct_ipv4"} 0
tailscaled_outbound_bytes_total{path="derp"} 2000
# TYPE tailscaled_inbound_dropped_packets_total counter
tailscaled_inbound_dropped_packets_total{reason="acl"} 35
tailscaled_inbound_dropped_packets_total{reason="multicast"} 500
# TYPE tailscaled_outbound_dropped_packets_total counter
tailscaled_outbound_dropped_packets_total{reason="multicast"} 200
# TYPE tailscaled_advertised_routes gauge
tailscaled_advertised_routes 3
# TYPE tailscaled_approved_routes gauge
tailscaled_approved_routes 2
# TYPE tailscaled_health_messages gauge
tailscaled_health_messages{type="warning"} 4
`
	prev := mustScrape(t, prevBody, start)
	cur := mustScrape(t, curBody, later)
	got := deriveTailscale(&prev, cur)

	// Inbound paired bytes: 500+0+200+200+0+0 = 900 over 10s, unknown stayed.
	near(t, got["in_bps"], 720)
	// Outbound derp +1000 over 10s. direct stayed 0.
	near(t, got["out_bps"], 800)
	// Path uses known labels of both directions: direct 500, derp 200+1000, relay 200.
	path, ok := got["path_percent"].(map[string]float64)
	if !ok {
		t.Fatalf("path %#v", got["path_percent"])
	}
	near(t, path["direct"], 500.0/19)
	near(t, path["derp"], 1200.0/19)
	near(t, path["peer_relay"], 200.0/19)
	near(t, got["acl_drops_per_sec"], 3)
	near(t, got["send_errors_per_sec"], 0)
	near(t, got["advertised_routes"], 3)
	near(t, got["approved_routes"], 2)
	near(t, got["health_warnings"], 4)

	first := deriveTailscale(nil, cur)
	for _, rate := range []string{"in_bps", "out_bps", "path_percent", "acl_drops_per_sec", "send_errors_per_sec"} {
		if value, waiting := first[rate]; !waiting || value != nil {
			t.Fatalf("first %s: %#v, present %v", rate, value, waiting)
		}
	}
	near(t, first["advertised_routes"], 3)

	resetBody := strings.Replace(
		curBody,
		`tailscaled_inbound_bytes_total{path="direct_ipv4"} 600`,
		`tailscaled_inbound_bytes_total{path="direct_ipv4"} 1`,
		1,
	)
	reset := mustScrape(t, resetBody, later.Add(10*time.Second))
	dropped := deriveTailscale(&cur, reset)
	if _, missing := dropped["in_bps"]; missing {
		t.Fatalf("reset in_bps %#v", dropped["in_bps"])
	}
	if _, missing := dropped["path_percent"]; missing {
		t.Fatalf("reset path %#v", dropped["path_percent"])
	}
	near(t, dropped["approved_routes"], 2)
}

func TestTailscaleMissingSeries(t *testing.T) {
	t.Parallel()
	start := time.Unix(1_700_000_000, 0)
	later := start.Add(10 * time.Second)
	prev := mustScrape(t, `
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="derp"} 0
# TYPE tailscaled_outbound_dropped_packets_total counter
tailscaled_outbound_dropped_packets_total{reason="multicast"} 1
# TYPE tailscaled_health_messages gauge
tailscaled_health_messages{type="info"} 2
`, start)
	cur := mustScrape(t, `
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="derp"} 0
# TYPE tailscaled_outbound_dropped_packets_total counter
tailscaled_outbound_dropped_packets_total{reason="multicast"} 4
# TYPE tailscaled_health_messages gauge
tailscaled_health_messages{type="info"} 2
`, later)
	got := deriveTailscale(&prev, cur)
	if _, missing := got["in_bps"]; missing {
		t.Fatal("inbound bytes metric is absent")
	}
	near(t, got["out_bps"], 0)
	path, ok := got["path_percent"].(map[string]float64)
	if !ok {
		t.Fatalf("path %#v", got["path_percent"])
	}
	near(t, path["direct"], 0)
	near(t, path["derp"], 0)
	near(t, path["peer_relay"], 0)
	if _, missing := got["acl_drops_per_sec"]; missing {
		t.Fatal("acl family is absent")
	}
	near(t, got["send_errors_per_sec"], 0)
	near(t, got["health_warnings"], 0)
	if _, missing := got["advertised_routes"]; missing {
		t.Fatal("advertised routes metric is absent")
	}

	first := deriveTailscale(nil, cur)
	if first["send_errors_per_sec"] != nil {
		t.Fatalf("first send errors %#v", first["send_errors_per_sec"])
	}

	unknownDown := mustScrape(t, `
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="derp"} 0
tailscaled_outbound_bytes_total{path="other"} 1
`, later.Add(10*time.Second))
	// The new "other" series is left out, so the rate stays usable.
	held := deriveTailscale(&cur, unknownDown)
	near(t, held["out_bps"], 0)
	// A decrease of that series then blanks the path.
	down := mustScrape(t, `
# TYPE tailscaled_outbound_bytes_total counter
tailscaled_outbound_bytes_total{path="derp"} 0
tailscaled_outbound_bytes_total{path="other"} 0
`, later.Add(20*time.Second))
	blank := deriveTailscale(&unknownDown, down)
	if _, missing := blank["path_percent"]; missing {
		t.Fatalf("decreased unknown path %#v", blank["path_percent"])
	}
	if _, missing := blank["out_bps"]; missing {
		t.Fatalf("decreased out %#v", blank["out_bps"])
	}
}

func TestNodeFigures(t *testing.T) {
	t.Parallel()
	expiry := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	routes := views.SliceOf([]netip.Prefix{netip.MustParsePrefix("10.20.0.0/16")})
	router := &ipnstate.PeerStatus{
		OS:            "linux",
		TailscaleIPs:  []netip.Addr{netip.MustParseAddr("100.64.0.2")},
		PrimaryRoutes: &routes,
		Active:        true,
		CurAddr:       "203.0.113.5:41641",
		Relay:         "nyc",
		KeyExpiry:     &expiry,
	}
	self := &ipnstate.PeerStatus{
		OS:           "linux",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1")},
		Active:       false,
	}
	st := &ipnstate.Status{
		Self: self,
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{
			key.NewNode().Public(): router,
		},
	}
	if peerWithIP(st, netip.MustParseAddr("10.20.0.50")) != nil {
		t.Fatal("subnet address matched the router")
	}
	if peerWithIP(st, netip.MustParseAddr("100.64.0.1")) != self {
		t.Fatal("self not matched")
	}
	got, ok := nodeViewFrom(peerWithIP(st, netip.MustParseAddr("100.64.0.2")))
	if !ok {
		t.Fatal("router missing")
	}
	if got.OS != "linux" || got.Path != "direct" || got.KeyExpiry != "2026-12-01T00:00:00Z" {
		t.Fatalf("node %+v", got)
	}
	if len(got.PrimaryRoutes) != 1 || got.PrimaryRoutes[0] != "10.20.0.0/16" {
		t.Fatalf("routes %v", got.PrimaryRoutes)
	}
	raw, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"primary_routes":["10.20.0.0/16"]`) {
		t.Fatalf("json %s", raw)
	}

	idle, ok := nodeViewFrom(self)
	if !ok || idle.Path != "idle" || idle.KeyExpiry != "" || len(idle.PrimaryRoutes) != 0 {
		t.Fatalf("self %+v", idle)
	}
	idleJSON, err := json.Marshal(idle)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(idleJSON), "key_expiry") || !strings.Contains(string(idleJSON), `"primary_routes":[]`) {
		t.Fatalf("self json %s", idleJSON)
	}

	relay := &ipnstate.PeerStatus{Active: true, Relay: "nyc", PeerRelay: "1.2.3.4:1:1"}
	if peerPath(relay) != "peer relay" {
		t.Fatalf("path %s", peerPath(relay))
	}
	relay.PeerRelay = ""
	if peerPath(relay) != "DERP nyc" {
		t.Fatalf("path %s", peerPath(relay))
	}
	relay.Active = false
	if peerPath(relay) != "idle" {
		t.Fatalf("a home DERP region counted as a path: %s", peerPath(relay))
	}
	if _, missing := nodeViewFrom(nil); missing {
		t.Fatal("nil peer")
	}
	if peerWithIP(nil, netip.MustParseAddr("100.64.0.1")) != nil {
		t.Fatal("nil status")
	}
}
