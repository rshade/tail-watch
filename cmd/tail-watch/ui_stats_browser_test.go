package main

import (
	"fmt"
	"log/slog"
	"maps"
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
)

func statsUIConfig() string {
	var b strings.Builder
	b.WriteString("collector: {state_dir: /unused, ui: true}\ntargets:\n")
	for i := range statsMonitorCount {
		fmt.Fprintf(&b, "  - {name: s%d, addr: 100.64.0.%d, checks: [icmp], stats: [node_exporter]}\n", i+1, i+1)
	}
	b.WriteString("  - {name: quiet, addr: 10.0.0.2, checks: [icmp]}\n")
	return b.String()
}

func seedStats(name string, view statsTargetView) *statsReader {
	reader := newStatsReader(slog.New(slog.DiscardHandler), nil, nil, nil, func() []Target { return nil }, nil)
	reader.mu.Lock()
	reader.views[name] = view
	reader.mu.Unlock()
	return reader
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
	view.At = time.Unix(0, 0).UTC()
	reader.views[name] = view
}

func viewerStatsPage(t *testing.T, reader *statsReader) playwright.Page {
	t.Helper()
	env := newAPIEnvFrom(t, statsUIConfig())
	env.mgr.stats = reader
	page := viewerUI(t, env)
	// The list arrives after load. Counting before that paint reports no buttons.
	waitVisibleWithin(t, page, `tr.monitor-row[data-name="s1"] button.stats-toggle`, uiPollInterval)
	return page
}

func jsNum(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case int:
		return float64(n), true
	case int64:
		return float64(n), true
	default:
		return 0, false
	}
}

func openFirstStats(t *testing.T, page playwright.Page) {
	t.Helper()
	if err := page.Locator(`button.stats-toggle[aria-label="Stats for s1"]`).Click(); err != nil {
		t.Fatal(err)
	}
}

func TestUIBrowserStatsCollapsed(t *testing.T) {
	t.Parallel()
	page := viewerStatsPage(t, nil)
	count, err := page.Locator("button.stats-toggle").Count()
	if err != nil {
		t.Fatal(err)
	}
	if count != statsMonitorCount {
		t.Fatalf("stats buttons %d", count)
	}
	open, err := page.Evaluate(`() => ({
		expanded: [...document.querySelectorAll("button.stats-toggle")].filter((b) => b.getAttribute("aria-expanded") === "true").length,
		visible: [...document.querySelectorAll("tr.stats-row")].filter((row) => !row.hidden).length,
		quiet: document.querySelector('tr.monitor-row[data-name="quiet"] button.stats-toggle') !== null,
	})`)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := open.(map[string]any)
	expanded, expandedOK := jsNum(got["expanded"])
	visible, visibleOK := jsNum(got["visible"])
	if !expandedOK || expanded != 0 || !visibleOK || visible != 0 || got["quiet"] != false {
		t.Fatalf("collapsed %#v", got)
	}
	openFirstStats(t, page)
	text, err := page.Locator(`tr.stats-row[data-name="s1"]`).TextContent()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Waiting for the first reading.") {
		t.Fatalf("waiting text %q", text)
	}
}

func TestUIBrowserStatsFocusAndEscape(t *testing.T) {
	t.Parallel()
	host := map[string]any{"cpu_percent": float64(statsCPUBefore), "ip_forwarding": false}
	view := statsTargetView{
		At: time.Unix(0, 0).UTC(),
		Node: &nodeFigures{
			OS: "linux", Path: "DERP <img src=x onerror=window.pwned=1>",
			KeyExpiry: "", PrimaryRoutes: []string{"10.20.0.0/16"},
		},
		Host:      &host,
		Tailscale: nil,
	}
	reader := seedStats("s1", view)
	page := viewerStatsPage(t, reader)
	openFirstStats(t, page)
	raw, err := page.Evaluate(`() => ({
		text: document.querySelector('tr.stats-row[data-name="s1"]').innerText,
		imgs: document.querySelectorAll("tr.stats-row img").length,
		pwned: window.pwned ?? null,
		focus: document.activeElement && document.activeElement.getAttribute("aria-label"),
	})`)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := raw.(map[string]any)
	text, _ := got["text"].(string)
	if !strings.Contains(text, "DERP <img src=x onerror=window.pwned=1>") ||
		!strings.Contains(text, "IP forwarding off") {
		t.Fatalf("row text %q", text)
	}
	imgs, imgsOK := jsNum(got["imgs"])
	if !imgsOK || imgs != 0 || got["pwned"] != nil {
		t.Fatalf("markup ran %#v", got)
	}
	if got["focus"] != "Stats for s1" {
		t.Fatalf("focus %v", got["focus"])
	}
	setHostCPU(reader, "s1", statsCPUAfter)
	waitVisibleWithin(t, page, `tr.stats-row[data-name="s1"]:has-text("CPU 96%")`, uiPollInterval+uiPollInterval)
	raw, err = page.Evaluate(`() => ({
		text: document.querySelector('tr.stats-row[data-name="s1"]').innerText,
		focus: document.activeElement && document.activeElement.getAttribute("aria-label"),
		open: document.querySelector('button.stats-toggle[aria-label="Stats for s1"]').getAttribute("aria-expanded"),
	})`)
	if err != nil {
		t.Fatal(err)
	}
	got, _ = raw.(map[string]any)
	text, _ = got["text"].(string)
	if !strings.Contains(text, "CPU 96%") || got["focus"] != "Stats for s1" || got["open"] != "true" {
		t.Fatalf("after update %#v", got)
	}
}

func TestUIBrowserStatsNarrow(t *testing.T) {
	t.Parallel()
	host := map[string]any{"cpu_percent": float64(statsCPUBefore), "mem_percent": float64(statsCPUBefore)}
	view := statsTargetView{
		At: time.Unix(0, 0).UTC(), Node: nil, Host: &host, Tailscale: nil,
	}
	page := viewerStatsPage(t, seedStats("s1", view))
	openFirstStats(t, page)
	if err := page.SetViewportSize(statsPhoneWidth, statsPhoneHeight); err != nil {
		t.Fatal(err)
	}
	raw, err := page.Evaluate(`() => {
		const line = document.querySelector(".stats-line");
		const title = line.querySelector(".stats-title").getBoundingClientRect();
		const figs = line.querySelector(".stats-figs").getBoundingClientRect();
		const doc = document.documentElement;
		return { scroll: doc.scrollWidth > doc.clientWidth + 1, stacked: title.bottom <= figs.top + 1 };
	}`)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := raw.(map[string]any)
	if got["scroll"] != false || got["stacked"] != true {
		t.Fatalf("narrow %#v", got)
	}
}

func TestUIBrowserStatsRequestFails(t *testing.T) {
	t.Parallel()
	host := map[string]any{"cpu_percent": float64(statsCPUBefore)}
	page := viewerStatsPage(t, seedStats("s1", statsTargetView{
		At: time.Unix(0, 0).UTC(), Node: nil, Host: &host, Tailscale: nil,
	}))
	openFirstStats(t, page)
	row := `tr.stats-row[data-name="s1"]`
	waitVisibleWithin(t, page, row+`:has-text("CPU 12%")`, uiPollInterval+uiPollInterval)
	const pattern = "**/api/v1/stats"
	if err := page.Route(pattern, func(r playwright.Route) { _ = r.Abort() }); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, row+`:has-text("Current figures are unavailable.")`, uiPollInterval+uiPollInterval)
	text, err := page.Locator(row).TextContent()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(text, "CPU") {
		t.Fatalf("old figures still shown: %q", text)
	}
	if err = page.Unroute(pattern); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, row+`:has-text("CPU 12%")`, uiPollInterval+uiPollInterval)
}
