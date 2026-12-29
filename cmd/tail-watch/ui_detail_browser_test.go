package main

import (
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mxschmitt/playwright-go"
	"tailscale.com/tstest"
)

const detailConfig = `
collector: {state_dir: /unused, ui: true}
targets:
  - {name: bield, addr: 100.64.0.1, checks: [icmp, 'tcp:445'], stats: [node_exporter, tailscale]}
  - {name: bield-web, addr: 100.64.0.1, checks: ['tcp:80'], parent: bield-up}
  - {name: bield-up, addr: 100.64.0.1, checks: [icmp], stats: [node_exporter]}
  - {name: routes, addr: 10.0.0.9, checks: [icmp]}
`

const hostilePath = "DERP <img src=x onerror=window.pwned=1>"

// detailEnv is one busy machine: ten good minutes, then a tcp:445 failure and
// a nearly full disk, with two rounds in which node_exporter was away.
func detailEnv(t *testing.T) *apiEnv {
	t.Helper()
	e := newAPIEnvFrom(t, detailConfig)
	h := e.keepHistory()
	clock, ok := h.clock.(*tstest.Clock)
	if !ok {
		t.Fatalf("clock %T", h.clock)
	}
	bield := e.registered("bield")
	host := map[string]any{
		"cpu_percent": 20.0, "mem_percent": 40.0, "disk_percent": 93.0, "conntrack_percent": 1.0,
		"net_in_bps": 2.5e6, "net_out_bps": 1e6, "uptime_secs": 90000.0, "ip_forwarding": true,
	}
	ts := map[string]any{
		"in_bps": 1000.0, "out_bps": 2000.0, "acl_drops_per_sec": 0.0, "send_errors_per_sec": 0.0,
		"health_warnings": 0.0, "advertised_routes": 1.0, "approved_routes": 1.0,
		"path_percent": map[string]any{"direct": 80.0, "derp": 20.0, "peer_relay": 0.0},
	}
	away := map[string]any{"error": statsReasonRefused}
	view := statsTargetView{
		At: clock.Now(), Host: &host, Tailscale: &ts,
		Node: &nodeFigures{
			OS: "linux", Path: hostilePath, KeyExpiry: "2027-01-24T00:00:00Z", PrimaryRoutes: []string{"10.20.0.0/16"},
		},
	}
	for i := range 40 {
		clock.Advance(statsInterval)
		round := view
		round.At = clock.Now()
		if i == 20 || i == 21 {
			round.Host = &away
		}
		h.addReading("bield", round)
		h.Observe(finished(bield, "icmp", time.Duration(i+1)*time.Millisecond, nil))
		var err error
		if i == 39 {
			err = errors.New("connection refused")
		}
		h.Observe(finished(bield, "tcp:445", 2*time.Millisecond, err))
	}
	clock.Advance(10 * time.Second)
	e.mgr.stats = seedStats("bield", view)
	return e
}

func openDetail(t *testing.T, page playwright.Page, name string) {
	t.Helper()
	clickSel(t, page, rowSel(name)+" .monitor-link")
	waitVisibleWithin(t, page, `#detail[data-name="`+name+`"] #detail-checks`, uiPollInterval)
}

func goTo(t *testing.T, page playwright.Page, path string) {
	t.Helper()
	base, err := url.Parse(page.URL())
	if err != nil {
		t.Fatal(err)
	}
	// A URL that differs only in its fragment would not load the page again.
	if _, err = page.Goto("about:blank"); err != nil {
		t.Fatal(err)
	}
	if _, err = page.Goto(base.Scheme + "://" + base.Host + path); err != nil {
		t.Fatal(err)
	}
}

func TestUIBrowserDetailPage(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, detailEnv(t))
	openDetail(t, page, "bield")
	if !strings.HasSuffix(page.URL(), "/ui/#monitor/bield") {
		t.Fatalf("url %s", page.URL())
	}
	got := evalMap(t, page, `() => {
		const rows = (id) => [...document.querySelectorAll(id + " tbody tr")].map((row) =>
			[...row.children].map((cell) => cell.innerText.replaceAll("\n", " ").trim()).join("|"));
		return {
			list: document.querySelector("#view-monitors").hidden,
			silence: document.querySelectorAll("#detail button").length,
			checks: rows("#detail-checks").join("\n"),
			figures: rows("#detail-figures").join("\n"),
			bars: document.querySelectorAll("#detail-checks tr:nth-child(1) .runs .run").length,
			failed: document.querySelectorAll("#detail-checks .run-fail .bar-mark").length,
			segments: document.querySelector('#detail-figures [data-label="Trend"] .trend-line').getAttribute("d").split("M").length - 1,
			imgs: document.querySelectorAll("#detail img").length,
			pwned: window.pwned ?? null,
		};
	}`)
	checks, _ := got["checks"].(string)
	figures, _ := got["figures"].(string)
	// The collector's clock is months away from the browser's, and ages follow it.
	wantChecks := "tcp:445 connection refused|Failed 10s ago|–|2 ms|2 ms to 2 ms|39 of 40|\n" +
		"icmp|Passed 10s ago|40 ms|21 ms|1 ms to 40 ms|40 of 40|"
	if checks != wantChecks {
		t.Errorf("checks:\n%s\nwant:\n%s", checks, wantChecks)
	}
	for _, want := range []string{
		"NEEDS ATTENTION\nDisk / Host|93%|93%|\nNODE\nPath from collector|" + hostilePath,
		"Node key|236 days left expires 2027-01-24||", "Primary routes|10.20.0.0/16||",
		"HOST\nCPU|20%|20%|\nMemory|40%|40%|\n", "Subnet routes|1 of 1 approved||",
		"Traffic by path|direct 80%, DERP 20%, peer relay 0%||", "ACL drops|0/s|0/s|",
	} {
		if !strings.Contains(figures, want) {
			t.Errorf("figures lack %q:\n%s", want, figures)
		}
	}
	bars := jsNum(got["bars"])
	failed := jsNum(got["failed"])
	segments := jsNum(got["segments"])
	// The failed bar is two marks with a notch between them, so it differs without color.
	if bars != 30 || failed != 2 || segments != 2 {
		t.Errorf("%v bars, %v failed marks, %v trend segments", bars, failed, segments)
	}
	silence := jsNum(got["silence"])
	if imgs := jsNum(got["imgs"]); imgs != 0 || got["pwned"] != nil || got["list"] != true || silence != 0 {
		t.Errorf("page %#v", got)
	}
}

func TestUIBrowserDetailNavigation(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, detailEnv(t))
	openDetail(t, page, "bield-web")
	waitSel(t, page, `#detail .facts a:has-text("bield-up")`)
	clickSel(t, page, `#detail p:has-text("Machine figures are on") a:has-text("bield-up")`)
	waitVisibleWithin(t, page, `#detail[data-name="bield-up"] .facts a:has-text("bield-web")`, uiPollInterval)
	waitSel(t, page, `#detail p:has-text("Waiting for the first reading.")`)
	if _, err := page.Reload(); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, `#detail h2:text-is("bield-up")`, uiPollInterval)
	for _, want := range []string{`#detail h2:text-is("bield-web")`, rowSel("bield")} {
		if _, err := page.GoBack(); err != nil {
			t.Fatal(err)
		}
		waitVisibleWithin(t, page, want, uiPollInterval)
	}
	if visible, err := page.Locator("#view-detail").IsVisible(); err != nil || visible {
		t.Fatalf("the monitor page is still shown over the list: %v %v", visible, err)
	}
}

func TestUIBrowserAlertLink(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, detailEnv(t))
	for _, tt := range []struct{ path, want string }{
		{"/#bield", `#detail h2:text-is("bield")`},
		{"/#routes", "#view-routes"},
		{"/ui/#monitor/routes", `#detail:has(h2:text-is("routes")) p:has-text("This monitor has no stats sources.")`},
		{"/#gone", `#detail p:has-text("No monitor is named gone.") a:has-text("See all monitors")`},
		{"/", rowSel("bield")},
	} {
		goTo(t, page, tt.path)
		waitVisibleWithin(t, page, tt.want, uiPollInterval)
	}
}

func TestUIBrowserDetailUpdatesKeepPlace(t *testing.T) {
	t.Parallel()
	e := detailEnv(t)
	page := editorUI(t, e)
	openDetail(t, page, "bield")
	if err := page.Locator("#detail button").Focus(); err != nil {
		t.Fatal(err)
	}
	setHostCPU(e.mgr.stats, "bield", 96)
	waitVisibleWithin(t, page, `#detail-figures tr:has-text("CPU"):has-text("96%")`, statsWait)
	if got := evalMap(t, page, `() => ({text: document.activeElement.textContent})`); got["text"] != "Silence" {
		t.Fatalf("focus %#v", got)
	}

	bar := page.Locator("#detail-checks tr:nth-child(1) .runs .run").Last()
	if err := bar.Hover(); err != nil {
		t.Fatal(err)
	}
	tip := `#tip:has-text("Failed"):has-text("10s ago")`
	waitSel(t, page, tip)
	setHostCPU(e.mgr.stats, "bield", 97)
	// Two polls, so the second answer certainly carries the new figure.
	for range 2 {
		if _, err := page.ExpectResponse("**/api/v1/stats", func() error { return nil },
			playwright.PageExpectResponseOptions{Timeout: new(float64(statsWait.Milliseconds()))}); err != nil {
			t.Fatal(err)
		}
	}
	waitSel(t, page, tip)
	if err := page.Mouse().Move(1, 1); err != nil {
		t.Fatal(err)
	}
	waitVisibleWithin(t, page, `#detail-figures tr:has-text("CPU"):has-text("97%")`, statsWait)
	waitHidden(t, page, "#tip")

	clickSel(t, page, "#detail button")
	waitSel(t, page, "#silence-dialog")
	fill(t, page, "#silence-reason", "disk swap")
	clickSel(t, page, "#silence-save")
	waitVisibleWithin(t, page, `#detail .silence-note:has-text("disk swap")`, uiPollInterval)
	clickSel(t, page, `#detail button:has-text("End silence")`)
	waitVisibleWithin(t, page, `#detail button:text-is("Silence")`, uiPollInterval)
}

// A slow answer must not put back what a later one already replaced.
func TestUIBrowserDetailIgnoresLateHistory(t *testing.T) {
	t.Parallel()
	e := detailEnv(t)
	page := editorUI(t, e)
	waitSel(t, page, rowSel("bield"))
	late := make(chan func() error, 1)
	var once sync.Once
	if err := page.Route("**/api/v1/targets/bield/history", func(route playwright.Route) {
		held := false
		once.Do(func() {
			held = true
			old, err := route.Fetch()
			late <- func() error {
				if err != nil {
					return err
				}
				var answer playwright.RouteFulfillOptions
				answer.Response = old
				return route.Fulfill(answer)
			}
		})
		if !held {
			_ = route.Continue()
		}
	}); err != nil {
		t.Fatal(err)
	}
	clickSel(t, page, rowSel("bield")+" .monitor-link")
	answer := <-late
	e.app.history.Observe(finished(e.registered("bield"), "icmp", time.Millisecond, nil))
	waitVisibleWithin(t, page, `#detail-checks tr:has-text("41 of 41")`, statsWait)
	if _, err := page.Evaluate(`() => {
		window.wentBack = false;
		new MutationObserver(() => {
			window.wentBack ||= !document.querySelector("#detail").textContent.includes("41 of 41");
		}).observe(document.querySelector("#detail"), {childList: true, subtree: true});
	}`); err != nil {
		t.Fatal(err)
	}
	if _, err := page.ExpectResponse("**/history", answer); err != nil {
		t.Fatal(err)
	}
	if _, err := page.ExpectResponse("**/api/v1/targets", func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	if got := evalMap(t, page, `() => ({wentBack: window.wentBack})`); got["wentBack"] != false {
		t.Fatal("a late response replaced newer runs")
	}
}

func TestUIBrowserDetailNarrowAndDark(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, detailEnv(t))
	if err := page.SetViewportSize(statsPhoneWidth, statsPhoneHeight); err != nil {
		t.Fatal(err)
	}
	openDetail(t, page, "bield")
	waitSel(t, page, "#detail-figures")
	wantNoSideScroll(t, page)
	got := evalMap(t, page, `() => {
		const rows = [...document.querySelectorAll("#detail-figures tbody tr:not(.group-row)")];
		const overlaps = rows.filter((row) => {
			const [label, value] = [...row.children].map((cell) => cell.getBoundingClientRect());
			return label.right > value.left && label.bottom > value.top;
		});
		return {
			overlaps: overlaps.map((row) => row.innerText).join("\n"),
			cards: rows.filter((row) => getComputedStyle(row).boxShadow !== "none").length,
			high: getComputedStyle(document.querySelector('#detail-figures td[data-label="Highest"]')).display,
		};
	}`)
	if cards := jsNum(got["cards"]); got["overlaps"] != "" || cards != 0 || got["high"] == "none" {
		t.Fatalf("narrow %#v", got)
	}
	colors := `() => ({
		text: getComputedStyle(document.querySelector("#detail h2")).color,
		bar: getComputedStyle(document.querySelector(".run-fail .bar-mark")).fill,
	})`
	light := evalMap(t, page, colors)
	if err := page.EmulateMedia(playwright.PageEmulateMediaOptions{
		ColorScheme: playwright.ColorSchemeDark, Contrast: nil, ForcedColors: nil, Media: nil, ReducedMotion: nil,
	}); err != nil {
		t.Fatal(err)
	}
	dark := evalMap(t, page, colors)
	if light["text"] == dark["text"] || light["bar"] == dark["bar"] {
		t.Fatalf("dark mode kept the light colors: %v %v", light, dark)
	}
}

// TestUIBrowserStatusPageLoadsNothing opens the prober's real page, whose
// template asks a public CDN for a script.
func TestUIBrowserStatusPageLoadsNothing(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, newAPIEnv(t))
	base := strings.TrimSuffix(page.URL(), "/ui/")
	var mu sync.Mutex
	var fetched, blocked []string
	if err := page.Route("**/*", func(r playwright.Route) {
		if u := r.Request().URL(); !strings.HasPrefix(u, base) {
			mu.Lock()
			fetched = append(fetched, u)
			mu.Unlock()
			_ = r.Abort()
			return
		}
		_ = r.Continue()
	}); err != nil {
		t.Fatal(err)
	}
	page.OnConsole(func(m playwright.ConsoleMessage) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(m.Text(), "Content Security Policy") {
			blocked = append(blocked, m.Text())
		}
	})
	if _, err := page.Goto(base + statusPagePath); err != nil {
		t.Fatal(err)
	}
	waitSel(t, page, "table")
	mu.Lock()
	defer mu.Unlock()
	if len(fetched) != 0 {
		t.Fatalf("the status page loaded %v", fetched)
	}
	if len(blocked) == 0 {
		t.Log("the prober page no longer asks for anything the policy blocks")
	}
}

// changesEnv is nyc-nas behind nyc-router, which has changed 19 times.
func changesEnv(t *testing.T) (*apiEnv, *changeLog, time.Time) {
	t.Helper()
	e, clock := historyAPI(t)
	c, err := newChangeLog(slog.New(slog.DiscardHandler), clock, e.dir, e.reg.registered)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.files.root.Close() })
	e.app.changes, e.mgr.changes = c, c
	e.mgr.routerOf = func(string) string { return "nyc-router" }
	for i := range 19 {
		change := newChange(changeRoutes, clock.Now(), "<img src=x onerror=window.pwned=1>")
		if i%2 == 1 {
			change.Kind = changeTags
		}
		change.Removed = []string{fmt.Sprintf("item-%d", i)}
		c.write("nyc-router", change)
		clock.Advance(20 * time.Minute)
	}
	return e, c, clock.Now()
}

func TestUIBrowserRecentChanges(t *testing.T) {
	t.Parallel()
	e, c, now := changesEnv(t)
	page := viewerUI(t, e)
	openDetail(t, page, "nyc-nas")
	waitVisibleWithin(t, page, "#detail-changes", uiPollInterval)
	const look = `() => {
		const rows = [...document.querySelectorAll("#detail-changes tbody tr")];
		return {
			rows: rows.length,
			first: rows[0].innerText.replace(/\s+/g, " "),
			link: rows[0].querySelector("a").getAttribute("href"),
			marked: rows.map((row, i) => (row.querySelector(".tone-down") ? i : "")).join(""),
			last: [...document.querySelectorAll("#detail h3")].at(-1).textContent,
			pwned: String(window.pwned),
		};
	}`
	got := evalMap(t, page, look)
	first, _ := got["first"].(string)
	if jsNum(got["rows"]) != 10 || got["link"] != "#monitor/nyc-router" || got["last"] != "Recent changes" ||
		got["marked"] != "" || got["pwned"] != "undefined" ||
		!strings.Contains(first, "<img src=x") || !strings.Contains(first, "stopped serving item-18") {
		t.Fatalf("up: %#v", got)
	}
	clickSel(t, page, `#detail button:has-text("Show 9 older")`)
	waitVisibleWithin(t, page, "#detail-changes tr:nth-child(19)", uiPollInterval)

	early := newChange(changeOnline, now.Add(-3*time.Minute), "nyc-router")
	c.write("nyc-router", early)
	late := newChange(changeOffline, now, "nyc-router")
	late.At = now.Add(-46 * time.Second)
	c.write("nyc-router", late)
	alerts := newFakeAlerts()
	down := now.Add(-time.Minute)
	alerts.setSnapshot(namedSnap("nyc-nas", 1, StateDown, down, down))
	e.mgr.mu.Lock()
	e.mgr.alerts = alerts
	e.mgr.mu.Unlock()
	waitVisibleWithin(
		t,
		page,
		`#detail-changes tr:first-child .tone-down:has-text("14s after it went down")`,
		statsWait,
	)
	if got = evalMap(t, page, look); jsNum(got["rows"]) != 21 || got["marked"] != "0" {
		t.Fatalf("down: %#v", got)
	}

	if err := page.SetViewportSize(statsPhoneWidth, statsPhoneHeight); err != nil {
		t.Fatal(err)
	}
	wantNoSideScroll(t, page)
	clickSel(t, page, "#detail-changes tr:first-child a")
	waitVisibleWithin(t, page, `#detail[data-name="nyc-router"] #detail-changes`, uiPollInterval)
	if got = evalMap(
		t,
		page,
		`() => ({rows: document.querySelectorAll("#detail-changes tbody tr").length})`,
	); jsNum(
		got["rows"],
	) != 10 {
		t.Fatalf("another monitor kept the older rows open: %#v", got)
	}
}

func TestUIBrowserNoRecentChanges(t *testing.T) {
	t.Parallel()
	page := viewerUI(t, detailEnv(t))
	openDetail(t, page, "bield")
	if got := evalMap(
		t,
		page,
		`() => ({text: document.querySelector("#detail").innerText})`,
	); strings.Contains(
		fmt.Sprint(got["text"]),
		"Recent changes",
	) {
		t.Fatal("a quiet monitor has the heading")
	}
}
