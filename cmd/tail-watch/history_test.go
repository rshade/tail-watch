package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"tailscale.com/tstest"
)

func historyTarget(t *testing.T, name string, checks ...string) *Target {
	t.Helper()
	target := new(Target)
	target.Name, target.Addr = name, "10.0.0.1"
	for _, c := range checks {
		target.Checks = append(target.Checks, mustCheck(t, c))
	}
	return target
}

func finished(target *Target, check string, latency time.Duration, err error) Result {
	return Result{
		Target: target, Check: check, Kind: "", Start: time.Time{}, Generation: 0,
		Latency: latency, Err: err, Ping: nil,
	}
}

func historyOf(t *testing.T, h *historyStore, name string) historyView {
	t.Helper()
	view, ok := h.view(name)
	if !ok {
		t.Fatalf("no history for %q", name)
	}
	return view
}

func TestHistoryWindow(t *testing.T) {
	t.Parallel()
	clock := tstimeClock()
	h := newHistoryStore(clock)
	target := historyTarget(t, "nas", "icmp")
	h.register(target)
	for range 240 {
		clock.Advance(30 * time.Second)
		h.Observe(finished(target, "icmp", time.Millisecond, nil))
	}
	runs := historyOf(t, h, "nas").Checks[0].Runs
	if oldest := clock.Now().Sub(runs[0].At); len(runs) != 61 || oldest != historyWindow {
		t.Fatalf("%d runs, oldest %s ago", len(runs), oldest)
	}
	clock.Advance(historyWindow + time.Second)
	view := historyOf(t, h, "nas")
	if len(view.Checks[0].Runs) != 0 || len(h.summary()) != 0 {
		t.Fatalf("a check that stopped running kept %d runs", len(view.Checks[0].Runs))
	}
}

func TestHistoryRunCap(t *testing.T) {
	t.Parallel()
	clock := tstimeClock()
	h := newHistoryStore(clock)
	target := historyTarget(t, "nas", "icmp")
	h.register(target)
	for range 1800 {
		clock.Advance(time.Second)
		h.Observe(finished(target, "icmp", time.Millisecond, nil))
	}
	runs := historyOf(t, h, "nas").Checks[0].Runs
	if len(runs) != historyMaxRuns || !runs[len(runs)-1].At.Equal(clock.Now()) {
		t.Fatalf("%d runs, newest %s, now %s", len(runs), runs[len(runs)-1].At, clock.Now())
	}
}

func TestHistoryFailedRun(t *testing.T) {
	t.Parallel()
	h := newHistoryStore(tstimeClock())
	target := historyTarget(t, "nas", "icmp", "tcp:445")
	h.register(target)
	h.Observe(finished(target, "tcp:445", time.Millisecond, nil))
	h.Observe(finished(target, "tcp:445", 5*time.Second, errors.New("connection refused")))
	h.Observe(finished(target, "icmp", 1500*time.Microsecond, nil))

	view := historyOf(t, h, "nas")
	if view.Checks[0].Check != "icmp" || view.Checks[1].Check != "tcp:445" {
		t.Fatalf("checks out of configured order: %+v", view.Checks)
	}
	tcp := view.Checks[1]
	if tcp.Error != "connection refused" || tcp.Runs[1].OK || tcp.Runs[1].LatencyMS != nil {
		t.Fatalf("failed run %+v", tcp)
	}
	sum := h.summary()["nas"]
	if sum.OK || sum.LatencyMS == nil || *sum.LatencyMS != 1.5 || sum.Passed != 2 || sum.Total != 3 {
		t.Fatalf("summary %+v", sum)
	}
	h.Observe(finished(target, "tcp:445", 4*time.Millisecond, nil))
	if got := historyOf(t, h, "nas").Checks[1].Error; got != "" {
		t.Fatalf("error %q kept after a pass", got)
	}
	if sum = h.summary()["nas"]; !sum.OK || *sum.LatencyMS != 4 {
		t.Fatalf("summary reports the slowest latest pass: %+v", sum)
	}
}

func TestHistoryWithheldError(t *testing.T) {
	t.Parallel()
	h := newHistoryStore(tstimeClock())
	target := historyTarget(t, "web", "icmp")
	h.register(target)
	h.Observe(finished(target, "icmp", 0, &httpResponseWithheldError{err: errors.New("token s3cret echoed")}))
	if got := historyOf(t, h, "web").Checks[0].Error; got != "response error withheld: target sends http_headers" {
		t.Fatalf("error %q", got)
	}
}

func TestHistoryDropsLateResults(t *testing.T) {
	t.Parallel()
	h := newHistoryStore(tstimeClock())
	before := historyTarget(t, "nas", "icmp")
	h.register(before)
	h.Observe(finished(before, "icmp", time.Millisecond, nil))
	after := historyTarget(t, "nas", "icmp")
	h.register(after)
	h.Observe(finished(before, "icmp", time.Millisecond, nil))
	if runs := historyOf(t, h, "nas").Checks[0].Runs; len(runs) != 0 {
		t.Fatalf("an edited monitor kept %d runs of its old definition", len(runs))
	}
	h.forget("nas")
	h.Observe(finished(after, "icmp", time.Millisecond, nil))
	if _, ok := h.view("nas"); ok {
		t.Fatal("a late result recreated the history of a deleted monitor")
	}
}

// historyApp is an app that runs execute against a scripted check.
func historyApp(t *testing.T, ui, once bool) *app {
	t.Helper()
	a := new(app)
	a.cfg, a.env, a.clock, a.pub = new(Config), new(fakeEnv), tstimeClock(), newPublisher()
	a.log = slog.New(slog.DiscardHandler)
	a.ui, a.once = ui, once
	a.startHistory()
	return a
}

func TestHistoryOnlyWithUI(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name     string
		ui, once bool
		want     bool
	}{{"off", false, false, false}, {"once", true, true, false}, {"on", true, false, true}} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := historyApp(t, tt.ui, tt.once)
			if got := a.history != nil; got != tt.want {
				t.Fatalf("history kept = %v, want %v", got, tt.want)
			}
			// The registry calls the store without asking whether the UI is on.
			reg := newRuntimeRegistry(t.Context(), a, nil)
			if err := reg.AddTarget(historyTarget(t, "nas", "icmp")); err != nil {
				t.Fatal(err)
			}
			if err := reg.RemoveTarget("nas"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestHistoryRecordsRechecksAndRemoval(t *testing.T) {
	t.Parallel()
	a := historyApp(t, true, false)
	reg := newRuntimeRegistry(t.Context(), a, nil)
	target := historyTarget(t, "nas", "icmp")
	if err := reg.AddTarget(target); err != nil {
		t.Fatal(err)
	}
	reg.runRecheck(t.Context(), target, target.Checks[0])
	if runs := historyOf(t, a.history, "nas").Checks[0].Runs; len(runs) != 1 {
		t.Fatalf("%d runs after a recheck", len(runs))
	}
	if err := reg.RemoveTarget("nas"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.history.view("nas"); ok {
		t.Fatal("history outlived the monitor")
	}
}

func TestHistoryReadingGaps(t *testing.T) {
	t.Parallel()
	clock := tstimeClock()
	h := newHistoryStore(clock)
	h.register(historyTarget(t, "lan", "icmp"))
	host := map[string]any{"cpu_percent": nil, "mem_percent": 75.0, "ip_forwarding": true}
	failed := map[string]any{"error": statsReasonRefused}
	h.addReading("lan", statsTargetView{At: clock.Now(), Node: nil, Host: &host, Tailscale: &failed})
	h.addReading("lan", statsTargetView{At: clock.Now(), Node: nil, Host: &failed, Tailscale: nil})
	h.addReading("gone", statsTargetView{At: clock.Now(), Node: nil, Host: &host, Tailscale: nil})

	stats := historyOf(t, h, "lan").Stats
	if len(stats) != 2 {
		t.Fatalf("%d readings", len(stats))
	}
	if first := stats[0]; len(first.Host) != 1 || first.Host["mem_percent"] != 75 || first.Tailscale != nil {
		t.Fatalf("a waiting rate or a failed source was recorded: %+v", first)
	}
	if stats[1].Host != nil {
		t.Fatalf("a failed read is not a gap: %+v", stats[1])
	}
	for range 200 {
		clock.Advance(statsInterval)
		h.addReading("lan", statsTargetView{At: clock.Now(), Node: nil, Host: &host, Tailscale: nil})
	}
	if got := len(historyOf(t, h, "lan").Stats); got != historyMaxReadings {
		t.Fatalf("%d readings, want %d", got, historyMaxReadings)
	}
}

// TestHistoryKeepsEveryNumericFigure fails when a new figure is derived from
// an exporter but not kept in history.
func TestHistoryKeepsEveryNumericFigure(t *testing.T) {
	t.Parallel()
	source, err := os.ReadFile("stats_figures.go")
	if err != nil {
		t.Fatal(err)
	}
	host, tailscale := historyHostKeys(), historyTailscaleKeys()
	kept := slices.Concat(host[:], tailscale[:])
	notNumbers := []string{"ip_forwarding", "path_percent"}
	for line := range strings.Lines(string(source)) {
		for _, before := range []string{`out["`, `(out, "`, `(out, prev, cur, "`, `(out, cur, "`} {
			_, rest, found := strings.Cut(line, before)
			if !found {
				continue
			}
			key, _, _ := strings.Cut(rest, `"`)
			if !slices.Contains(kept, key) && !slices.Contains(notNumbers, key) {
				t.Errorf("figure %q is not kept in history", key)
			}
		}
	}
}

func TestHistoryRecordsStatsRounds(t *testing.T) {
	t.Parallel()
	ln := serveStats(t, http.HandlerFunc(statsHandler))
	target := statsTarget(t, "lan", "10.20.0.50", "node_exporter")
	r := testReader(dialingEnv(dialListener(ln, nil)), nil, []Target{target}, nil)
	h := newHistoryStore(r.clock)
	h.register(&target)
	r.record = h.addReading
	r.round(t.Context())
	stats := historyOf(t, h, "lan").Stats
	if len(stats) != 1 || stats[0].Host["mem_percent"] != 75 {
		t.Fatalf("readings %+v", stats)
	}
}

func historyAPI(t *testing.T) (*apiEnv, *tstest.Clock) {
	t.Helper()
	e := newAPIEnv(t)
	clock := tstimeClock()
	h := newHistoryStore(clock)
	e.app.history = h
	e.mgr.history = h
	e.reg.mu.Lock()
	targets := []*Target{e.reg.byName["nyc-router"], e.reg.byName["nyc-nas"]}
	e.reg.mu.Unlock()
	for _, target := range targets {
		h.register(target)
	}
	h.Observe(finished(targets[1], "icmp", 2*time.Millisecond, nil))
	clock.Advance(time.Minute)
	h.Observe(finished(targets[1], "icmp", 3*time.Millisecond, nil))
	h.Observe(finished(targets[1], "tcp:445", 0, errors.New("connection refused")))
	return e, clock
}

func TestHistoryEndpoints(t *testing.T) {
	t.Parallel()
	e, clock := historyAPI(t)
	status, body := e.do(t, http.MethodGet, "/api/v1/summary", "")
	if status != http.StatusOK || strings.TrimSpace(body) !=
		`{"nyc-nas":{"ok":false,"latency_ms":3,"passed":2,"total":3}}` {
		t.Fatalf("summary: %d %s", status, body)
	}
	clock.Advance(time.Second)
	status, body = e.do(t, http.MethodGet, "/api/v1/targets/nyc-nas/history", "")
	var view historyView
	if err := json.Unmarshal([]byte(body), &view); status != http.StatusOK || err != nil {
		t.Fatalf("history: %d %v %s", status, err, body)
	}
	icmp := view.Checks[0]
	if !view.Now.Equal(clock.Now()) || icmp.Check != "icmp" || len(icmp.Runs) != 2 || *icmp.Runs[1].LatencyMS != 3 {
		t.Fatalf("history %s", body)
	}
	status, body = e.do(t, http.MethodGet, "/api/v1/targets/nyc-router/history", "")
	if status != http.StatusOK || !strings.Contains(body, `"runs":[]`) || !strings.Contains(body, `"stats":[]`) {
		t.Fatalf("before the first run: %d %s", status, body)
	}
	status, body = e.do(t, http.MethodGet, "/api/v1/targets/gone/history", "")
	if status != http.StatusNotFound || !strings.Contains(body, `"errors"`) {
		t.Fatalf("unknown: %d %s", status, body)
	}
}

func TestHistoryEndpointRoles(t *testing.T) {
	t.Parallel()
	e, _ := historyAPI(t)
	paths := []string{"/api/v1/summary", "/api/v1/targets/nyc-nas/history"}
	for _, tt := range []struct {
		grant string
		want  int
	}{{`{"role":"viewer"}`, http.StatusOK}, {`{"role":"owner"}`, http.StatusForbidden}} {
		e.useIdentity(whoisCaller("alice@example.com", "phone", nil, tt.grant))
		for _, path := range paths {
			status, body := e.do(t, http.MethodGet, path, "", withHeader("X-Forwarded-For", "100.64.0.7"))
			if status != tt.want || (status != http.StatusOK && strings.Contains(body, "icmp")) {
				t.Errorf("%s as %s: %d %s", path, tt.grant, status, body)
			}
		}
	}
}

func TestHistoryFollowsEdit(t *testing.T) {
	t.Parallel()
	e, _ := historyAPI(t)
	h := e.app.history
	if status, body := e.do(t, http.MethodPost, "/api/v1/targets",
		`{"name":"lab","addr":"10.0.0.9","checks":["icmp"]}`); status != http.StatusCreated {
		t.Fatalf("create: %d %s", status, body)
	}
	e.reg.mu.Lock()
	lab := e.reg.byName["lab"]
	e.reg.mu.Unlock()
	h.Observe(finished(lab, "icmp", time.Millisecond, nil))
	if runs := historyOf(t, h, "lab").Checks[0].Runs; len(runs) != 1 {
		t.Fatalf("%d runs of a created monitor", len(runs))
	}
	if status, body := e.do(t, http.MethodPut, "/api/v1/targets/lab",
		`{"name":"lab","addr":"10.0.0.10","checks":["icmp"]}`); status != http.StatusOK {
		t.Fatalf("edit: %d %s", status, body)
	}
	if runs := historyOf(t, h, "lab").Checks[0].Runs; len(runs) != 0 {
		t.Fatalf("%d runs of the old address kept", len(runs))
	}
	if status, _ := e.do(t, http.MethodDelete, "/api/v1/targets/lab", ""); status != http.StatusNoContent {
		t.Fatalf("delete: %d", status)
	}
	if status, _ := e.do(t, http.MethodGet, "/api/v1/targets/lab/history", ""); status != http.StatusNotFound {
		t.Fatalf("history of a deleted monitor: %d", status)
	}
}

// BenchmarkHistoryMemory reports what 200 monitors with two checks each and
// full history hold.
func BenchmarkHistoryMemory(b *testing.B) {
	const monitors = 200
	host := map[string]any{"cpu_percent": 1.0, "mem_percent": 2.0}
	for b.Loop() {
		var before, after runtime.MemStats
		runtime.GC()
		runtime.ReadMemStats(&before)
		clock := tstimeClock()
		h := newHistoryStore(clock)
		for i := range monitors {
			target := new(Target)
			target.Name = fmt.Sprintf("m%d", i)
			h.register(target)
			for range historyMaxRuns {
				h.Observe(finished(target, "icmp", time.Millisecond, nil))
				h.Observe(finished(target, "tcp:445", time.Millisecond, nil))
			}
			for range historyMaxReadings {
				h.addReading(target.Name, statsTargetView{At: clock.Now(), Node: nil, Host: &host, Tailscale: nil})
			}
		}
		runtime.GC()
		runtime.ReadMemStats(&after)
		b.ReportMetric(float64(after.HeapAlloc-before.HeapAlloc)/(1<<20), "MiB")
		runtime.KeepAlive(h)
	}
}
