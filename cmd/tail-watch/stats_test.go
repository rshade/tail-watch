package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tstest"
	"tailscale.com/types/key"
)

func TestStatsConfigAccepted(t *testing.T) {
	t.Parallel()
	cfg, err := parseConfig([]byte(`
targets:
  - name: router
    addr: 100.64.0.1
    checks: [icmp]
    stats: [node_exporter, tailscale]
  - name: custom
    addr: nas.tailnet.ts.net
    checks: [icmp]
    stats: ["node_exporter:9101"]
  - name: lan
    addr: 10.20.0.50
    checks: [icmp]
    stats: [node_exporter]
  - name: web
    addr: 10.0.0.1
    network: local
    checks: ["tcp:443"]
    stats: [node_exporter]
  - name: plain
    addr: 100.64.0.1
    checks: [icmp]
  - name: empty
    addr: 100.64.0.1
    checks: [icmp]
    stats: []
  - name: edges
    addr: "fd7a:115c:a1e0::1"
    checks: [icmp]
    stats: ["node_exporter:1", tailscale]
  - name: loopback
    addr: 127.0.0.1
    checks: [icmp]
    stats: ["node_exporter:65535"]
`))
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string]Target{}
	for _, target := range cfg.Targets {
		byName[target.Name] = target
	}

	router := byName["router"].Stats
	if len(router) != 2 || router[0].String() != "node_exporter" || router[0].Port != nodeExporterPort ||
		router[1].String() != "tailscale" || router[1].Port != tailscaleMetricsPort {
		t.Fatalf("router stats %+v", router)
	}
	custom := byName["custom"].Stats
	if len(custom) != 1 || custom[0].String() != "node_exporter:9101" || custom[0].Port != 9101 {
		t.Fatalf("custom stats %+v", custom)
	}
	if len(byName["lan"].Stats) != 1 || byName["lan"].Stats[0].Kind != statsNodeExporter {
		t.Fatalf("lan stats %+v", byName["lan"].Stats)
	}
	web := byName["web"]
	if web.Network != NetworkLocal || len(web.Stats) != 1 || web.Stats[0].Kind != statsNodeExporter {
		t.Fatalf("web %+v", web.Stats)
	}
	if byName["plain"].Stats != nil || byName["empty"].Stats != nil {
		t.Fatalf("plain %v empty %v", byName["plain"].Stats, byName["empty"].Stats)
	}
	edges := byName["edges"].Stats
	if len(edges) != 2 || edges[0].Port != 1 || edges[1].Kind != statsTailscale {
		t.Fatalf("edges %+v", edges)
	}
	if byName["loopback"].Stats[0].Port != maxStatsPort {
		t.Fatalf("loopback %+v", byName["loopback"].Stats)
	}
}

func TestStatsConfigRejected(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		src   string
		wants []string
	}{
		{
			name: "unknown source",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: [windows_exporter]}
`,
			wants: []string{"targets[0].stats[0]", "windows_exporter", "node_exporter", "tailscale"},
		},
		{
			name: "duplicate node_exporter",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: [node_exporter, "node_exporter:9101"]}
`,
			wants: []string{"targets[0].stats[1]", "duplicate stats source"},
		},
		{
			name: "duplicate tailscale",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: [tailscale, tailscale]}
`,
			wants: []string{"targets[0].stats[1]", "duplicate stats source"},
		},
		{
			name: "bad port",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: ["node_exporter:0"]}
`,
			wants: []string{"targets[0].stats[0]", "invalid node_exporter port"},
		},
		{
			name: "port past the end",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: ["node_exporter:65536"]}
`,
			wants: []string{"targets[0].stats[0]", "invalid node_exporter port"},
		},
		{
			name: "port not a number",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: ["node_exporter:abc"]}
`,
			wants: []string{"targets[0].stats[0]", "invalid node_exporter port"},
		},
		{
			name: "port on tailscale",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, checks: [icmp], stats: ["tailscale:5252"]}
`,
			wants: []string{"targets[0].stats[0]", "tailscale does not take a port"},
		},
		{
			name: "tailscale on a lan address",
			src: `
targets:
  - {name: nas, addr: 10.20.0.50, checks: [icmp], stats: [tailscale]}
`,
			wants: []string{"targets[0].stats[0]", "node's Tailscale address"},
		},
		{
			name: "tailscale on loopback",
			src: `
targets:
  - {name: nas, addr: 127.0.0.1, checks: [icmp], stats: [tailscale]}
`,
			wants: []string{"targets[0].stats[0]", "node's Tailscale address"},
		},
		{
			name: "tailscale on network local",
			src: `
targets:
  - {name: nas, addr: 100.64.0.1, network: local, checks: [icmp], stats: [tailscale]}
`,
			wants: []string{"targets[0].stats[0]", "not valid for network local", "Tailscale address"},
		},
		{
			name: "later target",
			src: `
targets:
  - {name: ok, addr: 100.64.0.1, checks: [icmp], stats: [node_exporter]}
  - {name: bad, addr: 100.64.0.1, checks: [icmp], stats: [node_exporter, snmp]}
`,
			wants: []string{"targets[1].stats[1]", "snmp", "accepted sources"},
		},
		{
			name: "local-only",
			src: `
collector: {local_only: true}
targets:
  - {name: web, addr: web.apps.svc, checks: ["tcp:443"], stats: [node_exporter]}
`,
			wants: []string{"stats is not valid in local-only mode"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			_, err := parseConfig([]byte(tt.src))
			if err == nil {
				t.Fatal("expected error")
			}
			for _, want := range tt.wants {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q missing %q", err, want)
				}
			}
		})
	}
}

func TestCopyTargetClonesStats(t *testing.T) {
	t.Parallel()
	src := &Target{
		Name:             "nas",
		Addr:             "",
		Site:             "",
		Severity:         "",
		Route:            "",
		Parent:           "",
		InsecureTLS:      false,
		HTTPHeaders:      nil,
		Interval:         0,
		Timeout:          0,
		FailThreshold:    0,
		RecoverThreshold: 0,
		FlapLimit:        0,
		FlapWindow:       0,
		Network:          "",
		Checks:           nil,
		Stats: []statsSource{{
			Kind: statsNodeExporter,
			Port: nodeExporterPort,
			raw:  "node_exporter",
		}},
		Implicit: false,
		Dynamic:  false,
		StableID: "",
		NodeID:   0,
	}
	out := copyTarget(src)
	out.Stats[0].Port = 1
	out.Stats = append(out.Stats, statsSource{Kind: statsTailscale, Port: 0, raw: ""})
	if src.Stats[0].Port != nodeExporterPort || len(src.Stats) != 1 {
		t.Fatalf("original stats changed: %+v", src.Stats)
	}
}

const (
	statsTestBytes   = 1000
	statsTestTimeout = 30 * time.Millisecond
	statsTestSlow    = 400 * time.Millisecond
	statsTestSettle  = 40 * time.Millisecond

	statsNodeSample = "" +
		"# TYPE node_memory_MemTotal_bytes gauge\n" +
		"node_memory_MemTotal_bytes 1000\n" +
		"# TYPE node_memory_MemAvailable_bytes gauge\n" +
		"node_memory_MemAvailable_bytes 250\n"
	statsTSSample = "" +
		"# TYPE tailscaled_advertised_routes gauge\n" +
		"tailscaled_advertised_routes 3\n"
)

func statsTarget(t *testing.T, name, addr string, raw ...string) Target {
	t.Helper()
	var stats []statsSource
	for _, item := range raw {
		src, err := parseStatsSource(item)
		if err != nil {
			t.Fatal(err)
		}
		stats = append(stats, src)
	}
	return Target{
		Name: name, Addr: addr, Site: "", Severity: "", Route: "", Parent: "",
		InsecureTLS: false, HTTPHeaders: nil, Interval: 0, Timeout: 0,
		FailThreshold: 0, RecoverThreshold: 0, FlapLimit: 0, FlapWindow: 0,
		Network: "", Checks: nil, Stats: stats, Implicit: false, Dynamic: false,
		StableID: "", NodeID: 0,
	}
}

func serveStats(t *testing.T, h http.Handler) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return ln
}

type dialRec struct {
	mu    sync.Mutex
	addrs []string
}

func (d *dialRec) add(addr string) {
	d.mu.Lock()
	d.addrs = append(d.addrs, addr)
	d.mu.Unlock()
}

func (d *dialRec) list() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]string, len(d.addrs))
	copy(out, d.addrs)
	return out
}

func (d *dialRec) contains(addr string) bool {
	return slices.Contains(d.list(), addr)
}

func dialListener(ln net.Listener, rec *dialRec) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, network, addr string) (net.Conn, error) {
		if rec != nil {
			rec.add(addr)
		}
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, ln.Addr().String())
	}
}

func statsHandler(w http.ResponseWriter, r *http.Request) {
	body := statsNodeSample
	if strings.HasSuffix(r.Host, ":5252") {
		body = statsTSSample
	}
	w.Header().Set("Content-Type", "text/plain; version=0.0.4")
	_, _ = io.WriteString(w, body)
}

func testReader(
	env netEnv,
	resolver statsResolver,
	targets []Target,
	status func(context.Context) (*ipnstate.Status, error),
) *statsReader {
	return newStatsReader(
		slog.New(slog.DiscardHandler), env, resolver, nil,
		func() []Target { return targets }, status,
	)
}

func partOf(t *testing.T, r *statsReader, name, kind string) map[string]any {
	t.Helper()
	view, ok := r.snapshot()[name]
	if !ok {
		t.Fatalf("no stats for %s", name)
	}
	var part *map[string]any
	switch kind {
	case "host":
		part = view.Host
	case "tailscale":
		part = view.Tailscale
	default:
		t.Fatalf("kind %s", kind)
	}
	if part == nil {
		t.Fatalf("%s %s missing, view %+v", name, kind, view)
	}
	return *part
}

func reasonOf(t *testing.T, r *statsReader, name, kind string) (string, string) {
	t.Helper()
	part := partOf(t, r, name, kind)
	reason, _ := part[dropReasonError].(string)
	detail, _ := part["detail"].(string)
	return reason, detail
}

type fixedResolver struct {
	ip  netip.Addr
	err error
}

func (f fixedResolver) resolve(context.Context, string) (netip.Addr, error) {
	return f.ip, f.err
}

type timeoutNetError struct{}

func (timeoutNetError) Error() string   { return "i/o timeout" }
func (timeoutNetError) Timeout() bool   { return true }
func (timeoutNetError) Temporary() bool { return true }

func dnsFailure(name string, timeout, notFound bool) error {
	return &net.DNSError{
		UnwrapErr: nil, Err: "lookup", Name: name, Server: "",
		IsTimeout: timeout, IsTemporary: timeout, IsNotFound: notFound,
	}
}

func TestStatsReaderAddresses(t *testing.T) {
	t.Parallel()
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	rec := &dialRec{mu: sync.Mutex{}, addrs: nil}
	env := dialingEnv(dialListener(ln, rec))
	v6 := "fd7a:115c:a1e0::1"
	targets := []Target{
		statsTarget(t, "lan", "10.20.0.50", "node_exporter"),
		statsTarget(t, "custom", "100.64.0.1", "node_exporter:9101"),
		statsTarget(t, "both", "100.64.0.2", "node_exporter", "tailscale"),
		statsTarget(t, "v6", v6, "tailscale"),
		statsTarget(t, "quiet", "100.64.0.3"),
	}
	self := &ipnstate.PeerStatus{
		OS: "linux", Active: true, CurAddr: "203.0.113.1:41641",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.1"), netip.MustParseAddr(v6)},
	}
	peer := &ipnstate.PeerStatus{
		OS: "linux", Active: true, CurAddr: "203.0.113.2:41641",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.2")},
	}
	st := &ipnstate.Status{
		Self: self,
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): peer},
	}
	r := testReader(env, nil, targets, func(context.Context) (*ipnstate.Status, error) {
		return st, nil
	})
	if r.snapshot() == nil || len(r.snapshot()) != 0 {
		t.Fatalf("snapshot before the first round: %#v", r.snapshot())
	}
	r.round(context.Background())

	got := rec.list()
	want := []string{
		"10.20.0.50:9100",
		"100.64.0.1:9101",
		"100.64.0.2:9100",
		"100.64.0.2:5252",
		net.JoinHostPort(v6, "5252"),
	}
	if len(got) != len(want) {
		t.Fatalf("dialed %v, want %v", got, want)
	}
	for _, addr := range want {
		if !rec.contains(addr) {
			t.Fatalf("dialed %v, missing %s", got, addr)
		}
	}
	if rec.contains("10.20.0.50:5252") || rec.contains("100.64.0.3:9100") || rec.contains("100.64.0.1:5252") {
		t.Fatalf("dialed an unconfigured source: %v", got)
	}
	if _, ok := r.snapshot()["quiet"]; ok {
		t.Fatal("target without stats was published")
	}
	lan := r.snapshot()["lan"]
	if lan.Node != nil || lan.Tailscale != nil {
		t.Fatalf("lan node %#v tailscale %#v", lan.Node, lan.Tailscale)
	}
	if partOf(t, r, "lan", "host")["mem_percent"] == nil {
		t.Fatal("lan host figures missing")
	}
	if r.snapshot()["custom"].Node == nil || r.snapshot()["custom"].Node.Path != "direct" {
		t.Fatalf("custom node %#v", r.snapshot()["custom"].Node)
	}
	if reason, detail := reasonOf(t, r, "both", "tailscale"); reason != "" || detail != "" {
		t.Fatalf("both tailscale %s %s", reason, detail)
	}
	if got := partOf(t, r, "both", "tailscale")["advertised_routes"]; got != float64(3) {
		t.Fatalf("advertised %#v", got)
	}
	if r.snapshot()["v6"].Node == nil || r.snapshot()["v6"].Node.OS != "linux" {
		t.Fatalf("v6 node %#v", r.snapshot()["v6"].Node)
	}
}

func TestStatsReaderNameResolution(t *testing.T) {
	t.Parallel()
	var hosts []string
	var mu sync.Mutex
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hosts = append(hosts, r.Host)
		mu.Unlock()
		statsHandler(w, r)
	}))
	rec := &dialRec{mu: sync.Mutex{}, addrs: nil}
	env := dialingEnv(dialListener(ln, rec))
	peer := &ipnstate.PeerStatus{
		OS: "linux", HostName: "nyc-router", DNSName: "nyc-router.tailnet.ts.net.",
		Active: true, CurAddr: "203.0.113.8:41641",
		TailscaleIPs: []netip.Addr{netip.MustParseAddr("100.64.0.8")},
	}
	st := &ipnstate.Status{
		Self: &ipnstate.PeerStatus{HostName: "monitor", OS: "linux"},
		Peer: map[key.NodePublic]*ipnstate.PeerStatus{key.NewNode().Public(): peer},
	}
	fetch := func(context.Context) (*ipnstate.Status, error) { return st, nil }
	resolver := newTSResolver(tstimeClock(), slog.New(slog.DiscardHandler), fetch)
	target := statsTarget(t, "nyc", "nyc-router", "node_exporter", "tailscale")
	r := testReader(env, resolver, []Target{target}, func(context.Context) (*ipnstate.Status, error) {
		return st, nil
	})
	r.round(context.Background())
	if !rec.contains("nyc-router:9100") || !rec.contains("100.64.0.8:5252") {
		t.Fatalf("dialed %v", rec.list())
	}
	if rec.contains("nyc-router:5252") || rec.contains("100.64.0.8:9100") {
		t.Fatalf("dialed the wrong address %v", rec.list())
	}
	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(strings.Join(hosts, ","), "100.64.0.8:5252") {
		t.Fatalf("hosts %v", hosts)
	}
	if r.snapshot()["nyc"].Node == nil || r.snapshot()["nyc"].Node.Path != "direct" {
		t.Fatalf("node %#v", r.snapshot()["nyc"].Node)
	}
}

func tstimeClock() *tstest.Clock {
	return tstest.NewClock(tstest.ClockOpts{
		Start: time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC), Step: 0, TimerChannelSize: 0, FollowRealTime: false,
	})
}

func TestStatsReaderNotTailscale(t *testing.T) {
	t.Parallel()
	called := false
	env := dialingEnv(func(context.Context, string, string) (net.Conn, error) {
		called = true
		return nil, errors.New("dialed")
	})
	resolver := fixedResolver{ip: netip.MustParseAddr("8.8.8.8"), err: nil}
	target := statsTarget(t, "nyc", "nyc-router", "tailscale")
	r := testReader(env, resolver, []Target{target}, nil)
	r.round(context.Background())
	if called {
		t.Fatal("dialed a non-tailscale address")
	}
	reason, detail := reasonOf(t, r, "nyc", "tailscale")
	if reason != statsReasonNotTailscale || detail != "" {
		t.Fatalf("reason %s detail %q", reason, detail)
	}
	if r.snapshot()["nyc"].Node != nil {
		t.Fatal("node figures for a non-peer")
	}
}

func TestStatsReaderResolveErrors(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "unresolved", err: dnsFailure("nyc-router", false, true), want: statsReasonUnresolved},
		{name: "dns timeout", err: dnsFailure("nyc-router", true, false), want: statsReasonTimeout},
		{name: "status down", err: errors.New("localapi"), want: statsReasonUnreachable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			rec := &dialRec{mu: sync.Mutex{}, addrs: nil}
			env := dialingEnv(func(_ context.Context, _, addr string) (net.Conn, error) {
				rec.add(addr)
				return nil, errors.New("dialed")
			})
			resolver := fixedResolver{ip: netip.Addr{}, err: tt.err}
			target := statsTarget(t, "nyc", "nyc-router", "tailscale", "node_exporter")
			r := testReader(env, resolver, []Target{target}, nil)
			r.round(context.Background())
			reason, _ := reasonOf(t, r, "nyc", "tailscale")
			if reason != tt.want {
				t.Fatalf("reason %s, want %s", reason, tt.want)
			}
			if rec.list()[0] != "nyc-router:9100" || len(rec.list()) != 1 {
				t.Fatalf("dialed %v", rec.list())
			}
		})
	}
}

func TestStatsReaderDialReasons(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		err  error
		want string
	}{
		{name: "refused", err: syscall.ECONNREFUSED, want: statsReasonRefused},
		{name: "host unreachable", err: syscall.EHOSTUNREACH, want: statsReasonUnreachable},
		{name: "net unreachable", err: syscall.ENETUNREACH, want: statsReasonUnreachable},
		{name: "host down", err: syscall.EHOSTDOWN, want: statsReasonUnreachable},
		{name: "net down", err: syscall.ENETDOWN, want: statsReasonUnreachable},
		{name: "other", err: errors.New("connection reset"), want: statsReasonUnreachable},
		{name: "deadline", err: context.DeadlineExceeded, want: statsReasonTimeout},
		{name: "net timeout", err: timeoutNetError{}, want: statsReasonTimeout},
		{name: "dns timeout", err: dnsFailure("nas", true, false), want: statsReasonTimeout},
		{name: "dns", err: dnsFailure("nas", false, true), want: statsReasonUnresolved},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			env := dialingEnv(func(context.Context, string, string) (net.Conn, error) {
				return nil, tt.err
			})
			target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
			r := testReader(env, nil, []Target{target}, nil)
			r.round(context.Background())
			reason, detail := reasonOf(t, r, "nas", "host")
			if reason != tt.want || detail != "" {
				t.Fatalf("got %s %q, want %s", reason, detail, tt.want)
			}
		})
	}
}

func TestStatsReaderPolicyDropTimesOut(t *testing.T) {
	t.Parallel()
	env := dialingEnv(func(ctx context.Context, _, _ string) (net.Conn, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	})
	target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
	r := testReader(env, nil, []Target{target}, nil)
	r.timeout = statsTestTimeout
	start := time.Now()
	r.round(context.Background())
	if time.Since(start) > time.Second {
		t.Fatalf("hung for %s", time.Since(start))
	}
	reason, _ := reasonOf(t, r, "nas", "host")
	if reason != statsReasonTimeout {
		t.Fatalf("reason %s", reason)
	}
}

func TestStatsReaderHTTPStatus(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		status int
	}{
		{name: "redirect", status: http.StatusFound},
		{name: "unauthorized", status: http.StatusUnauthorized},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, "http://127.0.0.1:1/metrics", tt.status)
			}))
			rec := &dialRec{mu: sync.Mutex{}, addrs: nil}
			env := dialingEnv(dialListener(ln, rec))
			target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
			r := testReader(env, nil, []Target{target}, nil)
			r.round(context.Background())
			reason, detail := reasonOf(t, r, "nas", "host")
			wantDetail := fmt.Sprintf("HTTP %d", tt.status)
			if reason != statsReasonHTTPStatus || detail != wantDetail {
				t.Fatalf("got %s %q", reason, detail)
			}
			if len(rec.list()) != 1 || rec.list()[0] != "10.20.0.50:9100" {
				t.Fatalf("dialed %v", rec.list())
			}
		})
	}
}

// A quoted summary or histogram name after a line of another metric makes the
// Prometheus parser write to a nil map. The panic would end the collector.
func TestStatsReaderParserPanic(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"summary", "histogram"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			body := "# TYPE node_x " + kind + "\nnode_y 1\n{\"node_x\",a=\"b\"} 1\n"
			ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
			r := testReader(dialingEnv(dialListener(ln, nil)), nil, []Target{target}, nil)
			r.round(context.Background())
			if reason, _ := reasonOf(t, r, "nas", "host"); reason != statsReasonNotMetrics {
				t.Fatalf("reason %q", reason)
			}
		})
	}
}

func TestStatsReaderNotMetrics(t *testing.T) {
	t.Parallel()
	bodies := []string{
		"this is not prometheus\n",
		"# TYPE windows_cpu_time_total counter\nwindows_cpu_time_total 1\n",
	}
	for _, body := range bodies {
		t.Run(body, func(t *testing.T) {
			t.Parallel()
			ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			env := dialingEnv(dialListener(ln, nil))
			target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
			r := testReader(env, nil, []Target{target}, nil)
			r.round(context.Background())
			reason, _ := reasonOf(t, r, "nas", "host")
			if reason != statsReasonNotMetrics {
				t.Fatalf("reason %s", reason)
			}
		})
	}
}

func TestStatsReaderTooLarge(t *testing.T) {
	t.Parallel()
	if statsMaxBody != 8<<20 {
		t.Fatalf("max body %d", statsMaxBody)
	}
	t.Run("content length", func(t *testing.T) {
		t.Parallel()
		ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Length", strconv.Itoa(statsMaxBody+1))
			w.WriteHeader(http.StatusOK)
		}))
		env := dialingEnv(dialListener(ln, nil))
		target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
		r := testReader(env, nil, []Target{target}, nil)
		r.round(context.Background())
		reason, _ := reasonOf(t, r, "nas", "host")
		if reason != statsReasonTooLarge {
			t.Fatalf("reason %s", reason)
		}
	})
	t.Run("body", func(t *testing.T) {
		t.Parallel()
		ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, strings.Repeat("x", 64))
		}))
		env := dialingEnv(dialListener(ln, nil))
		target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
		r := testReader(env, nil, []Target{target}, nil)
		r.maxBody = 32
		r.round(context.Background())
		reason, _ := reasonOf(t, r, "nas", "host")
		if reason != statsReasonTooLarge {
			t.Fatalf("reason %s", reason)
		}
	})
	var labels strings.Builder
	for i := range 8000 {
		labels.WriteString("a" + strconv.Itoa(i) + `="",`)
	}
	manyLabels := "node_x{" + labels.String() + "} 1\n"
	for name, body := range map[string]string{
		"labels on one line": manyLabels,
		"lines":              strings.Repeat("node_x 1\n", 100_001),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			target := statsTarget(t, "nas", "10.20.0.50", "node_exporter")
			r := testReader(dialingEnv(dialListener(ln, nil)), nil, []Target{target}, nil)
			r.round(context.Background())
			if reason, _ := reasonOf(t, r, "nas", "host"); reason != statsReasonTooLarge {
				t.Fatalf("reason %q", reason)
			}
		})
	}
}

func TestStatsReaderSlowExporter(t *testing.T) {
	t.Parallel()
	entered := make(chan struct{})
	var once sync.Once
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Host, "slow") {
			once.Do(func() { close(entered) })
			<-r.Context().Done()
			return
		}
		statsHandler(w, r)
	}))
	env := dialingEnv(dialListener(ln, nil))
	targets := []Target{
		statsTarget(t, "fast", "100.64.0.1", "node_exporter"),
		statsTarget(t, "slow", "slow-nas", "node_exporter"),
	}
	r := testReader(env, nil, targets, nil)
	r.timeout = statsTestSlow
	done := make(chan struct{})
	go func() {
		r.round(context.Background())
		close(done)
	}()
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("slow exporter was not contacted")
	}
	eventually(t, func() bool {
		view, ok := r.snapshot()["fast"]
		return ok && view.Host != nil && (*view.Host)[dropReasonError] == nil
	})
	select {
	case <-done:
		t.Fatal("round finished while the slow exporter was still blocked")
	default:
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("round did not finish after the slow read timed out")
	}
	reason, _ := reasonOf(t, r, "slow", "host")
	if reason != statsReasonTimeout {
		t.Fatalf("slow reason %s", reason)
	}
}

func TestStatsReaderConcurrency(t *testing.T) {
	t.Parallel()
	var entered atomic.Int32
	block := make(chan struct{})
	env := dialingEnv(func(ctx context.Context, _, _ string) (net.Conn, error) {
		entered.Add(1)
		select {
		case <-block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		return nil, syscall.ECONNREFUSED
	})
	targets := make([]Target, 0, statsConcurrency+1)
	for i := range statsConcurrency + 1 {
		targets = append(targets, statsTarget(t, fmt.Sprintf("t%d", i), "10.20.0.50", "node_exporter"))
	}
	r := testReader(env, nil, targets, nil)
	done := make(chan struct{})
	go func() {
		r.round(context.Background())
		close(done)
	}()
	eventually(t, func() bool { return entered.Load() == int32(statsConcurrency) })
	time.Sleep(statsTestSettle)
	if got := entered.Load(); got != int32(statsConcurrency) {
		t.Fatalf("in flight %d", got)
	}
	close(block)
	eventually(t, func() bool { return entered.Load() == int32(statsConcurrency+1) })
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("round did not finish")
	}
}

func TestStatsReaderStatusFailure(t *testing.T) {
	t.Parallel()
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	env := dialingEnv(dialListener(ln, nil))
	target := statsTarget(t, "nas", "100.64.0.1", "node_exporter")
	r := testReader(env, nil, []Target{target}, func(context.Context) (*ipnstate.Status, error) {
		return nil, errors.New("localapi down")
	})
	r.round(context.Background())
	view := r.snapshot()["nas"]
	if view.Node != nil || view.Host == nil || (*view.Host)["mem_percent"] == nil {
		t.Fatalf("view %+v", view)
	}
}

func TestStatsReaderHungStatus(t *testing.T) {
	t.Parallel()
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	env := dialingEnv(dialListener(ln, nil))
	started := make(chan struct{})
	target := statsTarget(t, "nas", "100.64.0.1", "node_exporter")
	r := testReader(env, nil, []Target{target}, func(ctx context.Context) (*ipnstate.Status, error) {
		close(started)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	r.timeout = statsTestSlow
	done := make(chan struct{})
	go func() {
		r.round(context.Background())
		close(done)
	}()
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("status was not called")
	}
	eventually(t, func() bool {
		view, ok := r.snapshot()["nas"]
		return ok && view.Host != nil && (*view.Host)[dropReasonError] == nil
	})
	if r.snapshot()["nas"].Node != nil {
		t.Fatal("node attached before status returned")
	}
	select {
	case <-done:
		t.Fatal("round finished while status was hung")
	default:
	}
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("round did not finish")
	}
	if r.snapshot()["nas"].Node != nil {
		t.Fatal("node attached after status failed")
	}
}

func TestStatsReaderSchedule(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		statsHandler(w, r)
	}))
	env := dialingEnv(dialListener(ln, nil))
	clock := tstimeClock()
	box := &targetBox{mu: sync.Mutex{}, list: []Target{statsTarget(t, "nas", "100.64.0.1", "node_exporter")}}
	r := newStatsReader(slog.New(slog.DiscardHandler), env, nil, clock, box.get, nil)
	r.started = make(chan struct{})
	go r.run(t.Context())
	select {
	case <-r.started:
	case <-time.After(2 * time.Second):
		t.Fatal("first round did not finish")
	}
	if hits.Load() != 1 {
		t.Fatalf("hits %d before the clock advanced", hits.Load())
	}
	clock.Advance(statsInterval - time.Second)
	time.Sleep(statsTestSettle)
	if hits.Load() != 1 {
		t.Fatalf("hits %d before the interval", hits.Load())
	}
	clock.Advance(time.Second)
	eventually(t, func() bool { return hits.Load() == 2 })
	box.set(nil)
	clock.Advance(statsInterval)
	eventually(t, func() bool { return len(r.snapshot()) == 0 })
	if hits.Load() != 2 {
		t.Fatalf("hits %d after the target was removed", hits.Load())
	}
}

type targetBox struct {
	mu   sync.Mutex
	list []Target
}

func (b *targetBox) get() []Target {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := make([]Target, len(b.list))
	copy(out, b.list)
	return out
}

func (b *targetBox) set(list []Target) {
	b.mu.Lock()
	b.list = list
	b.mu.Unlock()
}

func TestStatsReaderLogging(t *testing.T) {
	t.Parallel()
	var seq atomic.Int64
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		n := seq.Add(statsTestBytes)
		_, _ = fmt.Fprintf(w, "# TYPE node_network_receive_bytes_total counter\n"+
			"node_network_receive_bytes_total{device=%q} %d\n", "eth0", n)
	}))
	var dialErr atomic.Pointer[dialErrBox]
	env := dialingEnv(func(ctx context.Context, network, _ string) (net.Conn, error) {
		if box := dialErr.Load(); box != nil {
			return nil, box.err
		}
		var dialer net.Dialer
		return dialer.DialContext(ctx, network, ln.Addr().String())
	})
	var logs strings.Builder
	log := slog.New(slog.NewJSONHandler(&logs, nil))
	clock := tstimeClock()
	target := statsTarget(t, "nas", "100.64.0.1", "node_exporter")
	r := newStatsReader(log, env, nil, clock, func() []Target { return []Target{target} }, nil)

	r.round(context.Background())
	if !rateWaiting(t, r) {
		t.Fatal("first rate was not waiting")
	}
	clock.Advance(statsInterval)
	r.round(context.Background())
	near(t, partOf(t, r, "nas", "host")["net_in_bps"], float64(statsTestBytes*bitsPerByte)/statsInterval.Seconds())
	if logs.Len() != 0 {
		t.Fatalf("log before a failure: %s", logs.String())
	}

	dialErr.Store(&dialErrBox{err: syscall.ECONNREFUSED})
	r.round(context.Background())
	r.round(context.Background())
	if got := strings.Count(logs.String(), logStatsDown); got != 1 {
		t.Fatalf("unavailable logs %d\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), `"target":"nas"`) ||
		!strings.Contains(logs.String(), `"source":"node_exporter"`) {
		t.Fatalf("log fields %s", logs.String())
	}
	if !strings.Contains(logs.String(), `"level":"WARN"`) {
		t.Fatalf("level %s", logs.String())
	}

	dialErr.Store(nil)
	clock.Advance(statsInterval)
	r.round(context.Background())
	if !rateWaiting(t, r) {
		t.Fatal("rate after a failure was not waiting")
	}
	if got := strings.Count(logs.String(), logStatsRecovered); got != 1 {
		t.Fatalf("recovered logs %d\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), `"level":"INFO"`) {
		t.Fatalf("recovered level %s", logs.String())
	}

	dialErr.Store(&dialErrBox{err: syscall.EHOSTUNREACH})
	r.round(context.Background())
	if got := strings.Count(logs.String(), logStatsDown); got != 2 {
		t.Fatalf("unavailable logs %d\n%s", got, logs.String())
	}
}

type dialErrBox struct {
	err error
}

func rateWaiting(t *testing.T, r *statsReader) bool {
	t.Helper()
	value, ok := partOf(t, r, "nas", "host")["net_in_bps"]
	return ok && value == nil
}

func TestStatsReaderIgnoresProxy(t *testing.T) {
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	rec := &dialRec{mu: sync.Mutex{}, addrs: nil}
	env := dialingEnv(dialListener(ln, rec))
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:9")
	t.Setenv("http_proxy", "http://127.0.0.1:9")
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:9")
	t.Setenv("https_proxy", "http://127.0.0.1:9")
	t.Setenv("NO_PROXY", "")
	target := statsTarget(t, "nas", "100.64.0.1", "node_exporter")
	r := testReader(env, nil, []Target{target}, nil)
	r.round(context.Background())
	if rec.list()[0] != "100.64.0.1:9100" || len(rec.list()) != 1 {
		t.Fatalf("dialed %v", rec.list())
	}
	if partOf(t, r, "nas", "host")["mem_percent"] == nil {
		t.Fatal("proxy ate the reading")
	}
}

func TestStatsEndpoint(t *testing.T) {
	t.Parallel()
	e := newAPIEnv(t)
	status, body := e.do(t, http.MethodGet, "/api/v1/stats", "")
	if status != http.StatusOK || strings.TrimSpace(body) != "{}" {
		t.Fatalf("before a reading: %d %s", status, body)
	}

	ln := serveStats(t, http.HandlerFunc(statsHandler))
	env := dialingEnv(dialListener(ln, nil))
	target := statsTarget(t, "lan", "10.20.0.50", "node_exporter")
	r := testReader(env, nil, []Target{target}, nil)
	r.round(t.Context())
	e.mgr.stats = r

	status, body = e.do(t, http.MethodGet, "/api/v1/stats", "")
	if status != http.StatusOK {
		t.Fatalf("stats: %d %s", status, body)
	}
	var snap map[string]statsTargetView
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatal(err)
	}
	host := snap["lan"].Host
	if host == nil || (*host)["mem_percent"] == nil {
		t.Fatalf("lan %#v", snap["lan"])
	}
	if _, ok := snap["nyc-nas"]; ok {
		t.Fatal("a target that was not read was published")
	}
}

func TestStatsEndpointRole(t *testing.T) {
	t.Parallel()
	e := newAPIEnv(t)
	e.useIdentity(whoisCaller("alice@example.com", "phone", nil, `{"role":"viewer"}`))
	status, body := e.do(t, http.MethodGet, "/api/v1/stats", "", withHeader("X-Forwarded-For", "100.64.0.7"))
	if status != http.StatusOK || strings.TrimSpace(body) != "{}" {
		t.Fatalf("viewer: %d %s", status, body)
	}
	e.useIdentity(whoisCaller("alice@example.com", "phone", nil, `{"role":"owner"}`))
	status, body = e.do(t, http.MethodGet, "/api/v1/stats", "", withHeader("X-Forwarded-For", "100.64.0.7"))
	if status != http.StatusForbidden || !strings.Contains(body, "no role was granted") {
		t.Fatalf("no role: %d %s", status, body)
	}
}

func TestStatsListField(t *testing.T) {
	t.Parallel()
	e := newAPIEnvFrom(t, `
collector: {state_dir: /unused, ui: true}
targets:
  - {name: nyc-router, addr: 100.64.0.1, checks: [icmp], stats: ["node_exporter:9101", tailscale]}
  - {name: nyc-nas, addr: 10.0.0.2, checks: [icmp]}
`)
	status, body := e.do(t, http.MethodGet, "/api/v1/targets", "")
	if status != http.StatusOK {
		t.Fatalf("list: %d %s", status, body)
	}
	var views []struct {
		Name  string          `json:"name"`
		Stats json.RawMessage `json:"stats"`
	}
	if err := json.Unmarshal([]byte(body), &views); err != nil {
		t.Fatal(err)
	}
	got := map[string]json.RawMessage{}
	for _, v := range views {
		got[v.Name] = v.Stats
	}
	if string(got["nyc-router"]) != `["node_exporter:9101","tailscale"]` {
		t.Fatalf("router stats %s", got["nyc-router"])
	}
	if got["nyc-nas"] != nil {
		t.Fatalf("nas stats %s", got["nyc-nas"])
	}
}

func TestStatsCreateRefused(t *testing.T) {
	t.Parallel()
	e := newAPIEnv(t)
	body := `{"name":"lab-nas","addr":"10.9.0.1","checks":["icmp"],"stats":["node_exporter"]}`
	for _, req := range []struct{ method, path string }{
		{http.MethodPost, "/api/v1/targets"},
		{http.MethodPut, "/api/v1/targets/lab-nas"},
	} {
		status, resp := e.do(t, req.method, req.path, body)
		if status != http.StatusBadRequest || !strings.Contains(resp, "stats") {
			t.Errorf("%s %s: %d %s", req.method, req.path, status, resp)
		}
	}
	e.mgr.mu.Lock()
	saved := len(e.mgr.entries)
	e.mgr.mu.Unlock()
	if saved != 0 {
		t.Fatal("a refused body was saved")
	}
	if _, err := os.Stat(filepath.Join(e.dir, dynamicFileName)); !os.IsNotExist(err) {
		t.Fatalf("targets.json: %v", err)
	}
}

func TestStatsNotReadWhenUIOff(t *testing.T) {
	t.Parallel()
	cfg, err := parseConfig([]byte(`
targets:
  - {name: nyc, addr: 100.64.0.1, checks: [icmp], stats: [node_exporter]}
`))
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	a := new(app)
	a.cfg, a.log = cfg, slog.New(slog.NewJSONHandler(&logs, nil))
	a.env = new(fakeEnv)
	a.warnStatsWithoutUI()
	a.startStats(t.Context())
	if a.stats != nil {
		t.Fatal("reader started with the UI off")
	}
	out := logs.String()
	if strings.Count(out, logStatsUIOff) != 1 || !strings.Contains(out, `"level":"WARN"`) {
		t.Fatalf("log %s", out)
	}

	logs.Reset()
	a.ui, a.once = true, true
	a.warnStatsWithoutUI()
	a.startStats(t.Context())
	if logs.Len() != 0 || a.stats != nil {
		t.Fatalf("once: reader %v log %s", a.stats != nil, logs.String())
	}

	a.once = false
	a.log = slog.New(slog.DiscardHandler)
	a.env = dialingEnv(func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("connection refused")
	})
	a.startStats(t.Context())
	if a.stats == nil {
		t.Fatal("reader did not start with the UI on")
	}
}

func TestStatsEndpointNonFiniteSample(t *testing.T) {
	t.Parallel()
	e := newAPIEnv(t)
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Host, "10.20.0.52") {
			_, _ = io.WriteString(w, "node_nf_conntrack_entries 1e308\nnode_nf_conntrack_entries_limit 1e308\n")
			return
		}
		if !strings.HasPrefix(r.Host, "10.20.0.50") {
			statsHandler(w, r)
			return
		}
		_, _ = io.WriteString(w, "node_memory_MemTotal_bytes 1000\n"+
			"node_memory_MemAvailable_bytes NaN\nnode_boot_time_seconds +Inf\n"+
			"node_netstat_Ip_Forwarding NaN\n"+
			"node_nf_conntrack_entries 5\nnode_nf_conntrack_entries_limit 10\n")
	}))
	targets := []Target{
		statsTarget(t, "odd", "10.20.0.50", "node_exporter"),
		statsTarget(t, "huge", "10.20.0.52", "node_exporter"),
		statsTarget(t, "fine", "10.20.0.51", "node_exporter"),
	}
	r := testReader(dialingEnv(dialListener(ln, nil)), nil, targets, nil)
	r.round(t.Context())
	e.mgr.stats = r

	_, body := e.do(t, http.MethodGet, "/api/v1/stats", "")
	var snap map[string]statsTargetView
	if err := json.Unmarshal([]byte(body), &snap); err != nil {
		t.Fatalf("one exporter broke the response: %v\n%s", err, body)
	}
	if host := snap["fine"].Host; host == nil || (*host)["mem_percent"] == nil {
		t.Fatalf("fine %#v", snap["fine"])
	}
	odd := partOf(t, r, "odd", "host")
	near(t, odd["conntrack_percent"], 50)
	for _, key := range []string{"mem_percent", "uptime_secs", "ip_forwarding"} {
		if value, ok := odd[key]; ok {
			t.Errorf("%s published as %v from a non-finite sample", key, value)
		}
	}
}

type resolverFunc func(context.Context, string) (netip.Addr, error)

func (f resolverFunc) resolve(ctx context.Context, name string) (netip.Addr, error) {
	return f(ctx, name)
}

func TestStatsRateUsesReadTime(t *testing.T) {
	t.Parallel()
	const delay = 5 * time.Second
	var seq atomic.Int64
	ln := serveStats(t, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = fmt.Fprintf(w, "# TYPE tailscaled_inbound_bytes_total counter\n"+
			"tailscaled_inbound_bytes_total{path=%q} %d\n", pathDERP, seq.Add(statsTestBytes))
	}))
	clock := tstimeClock()
	var slow atomic.Bool
	slow.Store(true)
	resolver := resolverFunc(func(context.Context, string) (netip.Addr, error) {
		if slow.Load() {
			clock.Advance(delay)
		}
		return netip.MustParseAddr("100.64.0.1"), nil
	})
	targets := []Target{statsTarget(t, "nas", "nas", "tailscale")}
	r := newStatsReader(nil, dialingEnv(dialListener(ln, nil)), resolver, clock,
		func() []Target { return targets }, nil)
	r.round(t.Context())
	slow.Store(false)
	clock.Advance(statsInterval - delay)
	r.round(t.Context())
	near(t, partOf(t, r, "nas", "tailscale")["in_bps"],
		float64(statsTestBytes*bitsPerByte)/(statsInterval-delay).Seconds())
}

func TestStatsSlowLookupDoesNotHoldNodeExporter(t *testing.T) {
	t.Parallel()
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	release := make(chan struct{})
	resolver := resolverFunc(func(context.Context, string) (netip.Addr, error) {
		<-release
		return netip.MustParseAddr("100.64.0.1"), nil
	})
	targets := []Target{statsTarget(t, "nas", "nas", "node_exporter", "tailscale")}
	r := testReader(dialingEnv(dialListener(ln, nil)), resolver, targets, nil)
	done := make(chan struct{})
	go func() {
		defer close(done)
		r.round(t.Context())
	}()
	unblock := sync.OnceFunc(func() { close(release); <-done })
	defer unblock()
	eventually(t, func() bool { return r.snapshot()["nas"].Host != nil })
	if r.snapshot()["nas"].Tailscale != nil {
		t.Fatal("tailscale was read before its address resolved")
	}
	unblock()
	if partOf(t, r, "nas", "tailscale")["advertised_routes"] == nil {
		t.Fatal("tailscale was not read after the lookup")
	}
}

func TestStatsReaderServedByMountedUI(t *testing.T) {
	t.Parallel()
	e := newAPIEnvFrom(t, `
collector: {state_dir: /unused, ui: true}
targets:
  - {name: lan, addr: 10.20.0.50, checks: [icmp], stats: [node_exporter]}
`)
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	a := uiApp(e, "127.0.0.1:9109", slog.New(slog.DiscardHandler))
	a.env, a.pub = dialingEnv(dialListener(ln, nil)), newPublisher()
	a.startHistory()
	a.history.register(e.registered("lan"))
	a.startStats(t.Context())
	mux := http.NewServeMux()
	a.mountMonitorUI(mux)
	for _, path := range []string{"/api/v1/stats", "/api/v1/targets/lan/history"} {
		eventually(t, func() bool {
			rec := httptest.NewRecorder()
			mux.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, path, nil))
			return strings.Contains(rec.Body.String(), `"mem_percent":75`)
		})
	}
}

// TestStatsDialHasDeadline guards against a dropped SYN outliving its read:
// [http.Transport] detaches a dial from its request.
func TestStatsDialHasDeadline(t *testing.T) {
	t.Parallel()
	bounded := make(chan bool, 1)
	client := newStatsClient(dialingEnv(func(ctx context.Context, _, _ string) (net.Conn, error) {
		_, ok := ctx.Deadline()
		bounded <- ok
		return nil, syscall.ECONNREFUSED
	}))
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, metricsURL("100.64.0.1:9100"), nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := client.Do(req)
	if err == nil {
		_ = resp.Body.Close()
		t.Fatal("dial succeeded")
	}
	if !<-bounded {
		t.Fatal("exporter dial has no deadline")
	}
}
