package main

import (
	"testing"
	"time"
)

// A degraded monitor says so in the list and on its own page.
func TestUIBrowserDegradedOnBothViews(t *testing.T) {
	t.Parallel()
	e := newAPIEnvFrom(t, `
collector: {state_dir: /unused, ui: true}
defaults: {degrade: {enabled: true, threshold: 1}}
targets:
  - {name: rtr, addr: rtr, checks: [tsping]}
`)
	e.keepHistory()
	dt := newTestDegradeTracker(newTestClock(), e.mgr.cfg.Degrade, nil, nil, nil)
	e.mgr.degrade = dt
	target := degradeTestTarget("rtr")
	direct := pathInfo{Kind: pathDirect, Endpoint: "203.0.113.5:41641", DERP: "", Latency: 10 * time.Millisecond}
	derp := pathInfo{Kind: pathDERP, Endpoint: "", DERP: "nyc", Latency: 42 * time.Millisecond}
	dt.ObserveClassified(classifiedSample(target, "tsping", direct, direct.Latency, nil))
	dt.ObserveClassified(classifiedSample(target, "tsping", derp, derp.Latency, nil))

	page := viewerUI(t, e)
	note := `.degraded-note:has-text("Degraded: direct → derp (nyc)")`
	waitSel(t, page, rowSel("rtr")+" "+note)
	waitSel(t, page, rowSel("rtr")+" .badge-degraded")
	openDetail(t, page, "rtr")
	waitSel(t, page, "#detail "+note)
	waitSel(t, page, "#detail .detail-title .badge-degraded")
}
