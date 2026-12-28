package main

import (
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
)

const (
	statsMonitorCount = 6
	statsPhoneWidth   = 390
	statsPhoneHeight  = 800
	statsCPUBefore    = 12
	statsCPUAfter     = 96
	statsWait         = uiPollInterval + uiPollInterval
)

func statsUIConfig() string {
	var b strings.Builder
	b.WriteString("collector: {state_dir: /unused, ui: true}\ntargets:\n")
	for i := range statsMonitorCount {
		fmt.Fprintf(&b, "  - {name: s%d, addr: 100.64.0.%d, checks: [icmp], stats: [node_exporter]}\n", i+1, i+1)
	}
	b.WriteString("  - {name: quiet, addr: 10.0.0.2, checks: [icmp]}\n")
	// A valid name that every JavaScript object also inherits a property for.
	b.WriteString("  - {name: constructor, addr: 10.0.0.3, checks: [icmp]}\n")
	return b.String()
}

func seedStats(name string, view statsTargetView) *statsReader {
	reader := newStatsReader(slog.New(slog.DiscardHandler), nil, nil, nil, func() []Target { return nil }, nil)
	setView(reader, name, view)
	return reader
}

func setView(reader *statsReader, name string, view statsTargetView) {
	reader.mu.Lock()
	defer reader.mu.Unlock()
	reader.views[name] = view
}

func setHostCPU(reader *statsReader, name string, cpu float64) {
	reader.mu.Lock()
	defer reader.mu.Unlock()
	view := reader.views[name]
	host := map[string]any{}
	if view.Host != nil {
		maps.Copy(host, *view.Host)
	}
	host["cpu_percent"] = cpu
	view.Host = &host
	reader.views[name] = view
}

func hostView(host map[string]any) statsTargetView {
	return statsTargetView{At: time.Unix(0, 0).UTC(), Node: nil, Host: &host, Tailscale: nil}
}

// registered returns the live target, which is what a finished check carries.
func (e *apiEnv) registered(name string) *Target {
	e.reg.mu.Lock()
	defer e.reg.mu.Unlock()
	return e.reg.byName[name]
}

// keepHistory gives e a history store that knows every monitor.
func (e *apiEnv) keepHistory() *historyStore {
	h := newHistoryStore(tstimeClock())
	e.app.history, e.mgr.history = h, h
	for _, target := range e.mgr.cfg.Targets {
		h.register(e.registered(target.Name))
	}
	return h
}

func statsEnv(t *testing.T, reader *statsReader) *apiEnv {
	t.Helper()
	e := newAPIEnvFrom(t, statsUIConfig())
	e.mgr.stats = reader
	e.keepHistory()
	return e
}

func rowSel(name string) string { return fmt.Sprintf(`tr.monitor-row[data-name=%q]`, name) }

func evalMap(t *testing.T, page playwright.Page, js string) map[string]any {
	t.Helper()
	raw, err := page.Evaluate(js)
	if err != nil {
		t.Fatal(err)
	}
	got, ok := raw.(map[string]any)
	if !ok {
		t.Fatalf("not an object: %#v", raw)
	}
	return got
}

func TestUIBrowserStatsColumn(t *testing.T) {
	t.Parallel()
	reader := seedStats("s1", hostView(map[string]any{"cpu_percent": 2.0, "mem_percent": 30.0, "disk_percent": 15.0}))
	setView(reader, "s2", hostView(map[string]any{"error": statsReasonRefused}))
	setView(reader, "s3", hostView(map[string]any{"cpu_percent": 5.0, "conntrack_percent": 95.0}))
	e := statsEnv(t, reader)
	h := e.app.history
	for _, name := range []string{"s1", "quiet"} {
		h.Observe(finished(e.registered(name), "icmp", 2*time.Millisecond, nil))
	}
	h.Observe(finished(e.registered("s4"), "icmp", 0, errors.New("timeout")))
	page := viewerUI(t, e)
	waitVisibleWithin(t, page, rowSel("s1")+` .gauge`, uiPollInterval)

	for name, want := range map[string]string{
		"s1": "2 ms|1/1 passed|CPU|2%|Mem|30%|Disk|15%", "s2": "node_exporter not running",
		"s3": "CPU|5%|Connection table: 95%", "s4": "Failing|0/1 passed", "quiet": "2 ms|1/1 passed", "s5": "",
		"constructor": "",
	} {
		text, err := page.Locator(rowSel(name) + " .summary").InnerText()
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.Join(strings.FieldsFunc(text, func(r rune) bool { return r == '\n' }), "|"); got != want {
			t.Errorf("%s shows %q, want %q", name, got, want)
		}
	}
	got := evalMap(t, page, `() => ({
		bars: document.querySelectorAll('tr[data-name="s1"] .meter-fill').length,
		disk: document.querySelectorAll('tr[data-name="s1"] .meter-fill')[2].getBoundingClientRect().width
			/ document.querySelectorAll('tr[data-name="s1"] .meter')[2].getBoundingClientRect().width,
		site: getComputedStyle(document.querySelector("th.site-col")).display,
	})`)
	disk := jsNum(got["disk"])
	if bars := jsNum(got["bars"]); bars != 3 || disk < 0.14 || disk > 0.16 || got["site"] != "none" {
		t.Fatalf("list %#v", got)
	}
}

// jsNum reads a number the page returned, and is NaN for anything else.
func jsNum(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int:
		return float64(n)
	default:
		return math.NaN()
	}
}

// fixedStates answers the list with set alert states.
type fixedStates map[string]State

func (f fixedStates) Snapshots() []alertSnapshot {
	out := make([]alertSnapshot, 0, len(f))
	for name, state := range f {
		var snap alertSnapshot
		snap.Name, snap.State = name, state
		out = append(out, snap)
	}
	return out
}

func TestUIBrowserListOrder(t *testing.T) {
	t.Parallel()
	e := newAPIEnvFrom(t, `
collector: {state_dir: /unused, ui: true}
targets:
  - {name: a, addr: 10.0.0.1, checks: [icmp]}
  - {name: router, addr: 10.0.0.2, checks: [icmp]}
  - {name: behind, addr: 10.0.0.3, site: nyc, checks: [icmp], parent: router}
  - {name: last, addr: 10.0.0.4, checks: [icmp]}
`)
	e.mgr.alerts = fixedStates{"a": StateUp, "router": StateUp, "behind": StateSuppressed, "last": StateDown}
	page := viewerUI(t, e)
	waitVisibleWithin(t, page, rowSel("last"), uiPollInterval)
	got := evalMap(t, page, `() => ({
		order: [...document.querySelectorAll("#rows tr")].map((row) => row.dataset.name).join(" "),
		site: getComputedStyle(document.querySelector("th.site-col")).display !== "none",
	})`)
	if got["order"] != "last behind a router" || got["site"] != true {
		t.Fatalf("list %#v", got)
	}
}

func TestUIBrowserStatsKeepFocus(t *testing.T) {
	t.Parallel()
	reader := seedStats("s1", hostView(map[string]any{"cpu_percent": float64(statsCPUBefore)}))
	e := statsEnv(t, reader)
	page := viewerUI(t, e)
	waitVisibleWithin(t, page, rowSel("s1")+` .gauge:has-text("12%")`, uiPollInterval)
	if err := page.Locator(rowSel("s2") + " .monitor-link").Focus(); err != nil {
		t.Fatal(err)
	}
	setHostCPU(reader, "s1", statsCPUAfter)
	waitVisibleWithin(t, page, rowSel("s1")+` .gauge:has-text("96%")`, statsWait)
	focus := `() => ({name: document.activeElement.textContent})`
	if got := evalMap(t, page, focus); got["name"] != "s2" {
		t.Fatalf("focus after new figures %#v", got)
	}
	// A state change rebuilds the rows and moves this one to the top.
	e.mgr.mu.Lock()
	e.mgr.alerts = fixedStates{"s2": StateDown}
	e.mgr.mu.Unlock()
	waitVisibleWithin(t, page, `#rows tr:first-child[data-name="s2"]`, statsWait)
	if got := evalMap(t, page, focus); got["name"] != "s2" {
		t.Fatalf("focus after a rebuild %#v", got)
	}
}

func TestUIBrowserStatsNarrow(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, statsEnv(t, seedStats("s1", hostView(map[string]any{
		"cpu_percent": 12.0, "mem_percent": 12.0, "disk_percent": 12.0, "conntrack_percent": 95.0,
	}))))
	waitVisibleWithin(t, page, rowSel("s1")+` .gauge`, uiPollInterval)
	if err := page.SetViewportSize(statsPhoneWidth, statsPhoneHeight); err != nil {
		t.Fatal(err)
	}
	wantNoSideScroll(t, page)
}

func wantNoSideScroll(t *testing.T, page playwright.Page) {
	t.Helper()
	got := evalMap(t, page, `() => {
		const width = document.documentElement.clientWidth;
		const past = [...document.querySelectorAll("main *")].filter((n) => !n.closest("thead") && n.getBoundingClientRect().right > width + 1);
		return {scroll: document.documentElement.scrollWidth, width, past: past.map((n) => n.outerHTML.slice(0, 80)).join("\n")};
	}`)
	scroll := jsNum(got["scroll"])
	if width := jsNum(got["width"]); math.IsNaN(scroll) || scroll > width || got["past"] != "" {
		t.Fatalf("wider than the viewport: %#v", got)
	}
}

func TestUIBrowserStatsRequestFails(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, statsEnv(t, seedStats("s1", hostView(map[string]any{"cpu_percent": float64(statsCPUBefore)}))))
	clickSel(t, page, rowSel("s1")+" .monitor-link")
	figure := `#detail-figures:has-text("12%")`
	waitVisibleWithin(t, page, figure, statsWait)
	const pattern = "**/api/v1/stats"
	if err := page.Route(pattern, func(r playwright.Route) { _ = r.Abort() }); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, `#detail:has-text("Current figures are unavailable.")`, statsWait)
	if text := textOf(t, page, "#detail"); strings.Contains(text, "CPU") {
		t.Fatalf("old figures still shown: %q", text)
	}
	if err := page.Unroute(pattern); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, figure, statsWait)
}

// TestUIBrowserEditorListFits has every column an editor can see, so Edit and
// Delete must not be cut off at the right edge of the panel.
func TestUIBrowserEditorListFits(t *testing.T) {
	t.Parallel()
	view := hostView(map[string]any{"cpu_percent": 12.0, "mem_percent": 34.0, "disk_percent": 56.0})
	e := newAPIEnvFrom(t, `
collector: {state_dir: /unused, ui: true}
targets:
  - {name: nyc-router-primary, addr: 100.124.187.145, site: nyc, checks: [icmp, 'tls:8443|14d|warn'], stats: [node_exporter]}
`)
	e.mgr.stats = seedStats("nyc-router-primary", view)
	e.keepHistory()
	if code, body := e.do(
		t,
		"POST",
		"/api/v1/targets",
		`{"name":"lab-printer","addr":"100.124.187.146","site":"lab","checks":["icmp"]}`,
	); code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	page := editorUI(t, e)
	waitVisibleWithin(t, page, rowSel("lab-printer")+` [aria-label="Delete lab-printer"]`, uiPollInterval)
	waitSel(t, page, rowSel("nyc-router-primary")+` .gauge:has-text("CPU")`)
	for _, width := range []int{941, 1152, 1201, 1280, 1440, 1920} {
		if err := page.SetViewportSize(width, statsPhoneHeight); err != nil {
			t.Fatal(err)
		}
		got := evalMap(t, page, `() => {
			const wrap = document.querySelector("#rows").closest(".table-wrap");
			return {table: wrap.scrollWidth, panel: wrap.clientWidth};
		}`)
		if table, panel := jsNum(got["table"]), jsNum(got["panel"]); math.IsNaN(table) || table > panel {
			t.Errorf("at %dpx the list is %v wide in a %v panel", width, table, panel)
		}
	}
}
