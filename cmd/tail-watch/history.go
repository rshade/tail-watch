package main

import (
	"math"
	"sync"
	"time"

	"tailscale.com/tstime"
)

const (
	historyWindow      = 30 * time.Minute
	historyMaxRuns     = 360
	historyMaxReadings = 120
)

// historyRun is one finished run of a check. latency is zero for a failure.
type historyRun struct {
	at      time.Time
	latency time.Duration
	ok      bool
}

const historyFigures = 7

// historyHostKeys and historyTailscaleKeys are the numeric figures a reading
// keeps, by their position in figureRow. Fixed rows cost a fraction of a map.
func historyHostKeys() [historyFigures]string {
	return [historyFigures]string{
		"cpu_percent", "mem_percent", "disk_percent", "conntrack_percent",
		"net_in_bps", "net_out_bps", "uptime_secs",
	}
}

func historyTailscaleKeys() [historyFigures]string {
	return [historyFigures]string{
		"in_bps", "out_bps", "acl_drops_per_sec", "send_errors_per_sec",
		"health_warnings", "advertised_routes", "approved_routes",
	}
}

// figureRow holds one source's figures. NaN is a figure that is missing: its
// source failed, or it is absent or waiting. It is never stored as zero.
type figureRow [historyFigures]float64

func newFigureRow(keys [historyFigures]string, part *map[string]any) figureRow {
	var row figureRow
	for i, key := range keys {
		row[i] = math.NaN()
		if part == nil {
			continue
		}
		if number, ok := (*part)[key].(float64); ok {
			row[i] = number
		}
	}
	return row
}

// view is the row by name without the missing figures, nil when all are.
func (r *figureRow) view(keys [historyFigures]string) map[string]float64 {
	var out map[string]float64
	for i, value := range r {
		if math.IsNaN(value) {
			continue
		}
		if out == nil {
			out = make(map[string]float64, historyFigures)
		}
		out[keys[i]] = value
	}
	return out
}

// historyReading is one round of stats.
type historyReading struct {
	at        time.Time
	host      figureRow
	tailscale figureRow
}

type checkHistory struct {
	runs []historyRun
	err  string
}

type monitorHistory struct {
	target   *Target
	checks   map[string]*checkHistory
	readings []historyReading
}

// historyStore keeps the recent runs and readings of every registered monitor
// for the UI. It lives only in memory and does no I/O, so observing a result
// cannot delay the alerter. A nil store, which is what the app holds while the
// UI is off, records nothing.
type historyStore struct {
	clock tstime.Clock

	mu       sync.Mutex
	monitors map[string]*monitorHistory
}

func newHistoryStore(clock tstime.Clock) *historyStore {
	if clock == nil {
		clock = tstime.StdClock{}
	}
	return &historyStore{clock: clock, mu: sync.Mutex{}, monitors: map[string]*monitorHistory{}}
}

// register starts an empty history for t, dropping any that t's name had.
func (h *historyStore) register(t *Target) {
	if h == nil || t == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.monitors[t.Name] = &monitorHistory{target: t, checks: map[string]*checkHistory{}, readings: nil}
}

func (h *historyStore) has(name string) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.monitors[name] != nil
}

func (h *historyStore) forget(name string) {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.monitors, name)
}

// Observe records one run. A run whose target is no longer the registered one
// finished after an edit or a delete, and is dropped.
func (h *historyStore) Observe(res Result) {
	if h == nil || res.Target == nil {
		return
	}
	at := h.clock.Now()
	run := historyRun{at: at, latency: 0, ok: res.Err == nil}
	if run.ok {
		run.latency = res.Latency
		if run.latency <= 0 && !res.Start.IsZero() {
			run.latency = max(0, at.Sub(res.Start))
		}
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	mon := h.monitors[res.Target.Name]
	if mon == nil || mon.target != res.Target {
		return
	}
	chk := mon.checks[res.Check]
	if chk == nil {
		chk = &checkHistory{runs: nil, err: ""}
		mon.checks[res.Check] = chk
	}
	chk.err = ""
	if res.Err != nil {
		chk.err = res.Err.Error()
	}
	chk.runs = append(recentRuns(chk.runs, at, historyMaxRuns-1), run)
}

// addReading records the figures of one stats round.
func (h *historyStore) addReading(name string, view statsTargetView) {
	if h == nil {
		return
	}
	reading := historyReading{
		at:        view.At,
		host:      newFigureRow(historyHostKeys(), view.Host),
		tailscale: newFigureRow(historyTailscaleKeys(), view.Tailscale),
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	mon := h.monitors[name]
	if mon == nil {
		return
	}
	mon.readings = append(recentReadings(mon.readings, h.clock.Now(), historyMaxReadings-1), reading)
}

func recentRuns(runs []historyRun, now time.Time, limit int) []historyRun {
	return trimOld(runs, func(r historyRun) time.Time { return r.at }, now, limit)
}

func recentReadings(readings []historyReading, now time.Time, limit int) []historyReading {
	return trimOld(readings, func(r historyReading) time.Time { return r.at }, now, limit)
}

// trimOld drops the oldest items that are past the window or over limit. It
// shifts in place, so the backing array stops growing once it is full.
func trimOld[T any](items []T, at func(T) time.Time, now time.Time, limit int) []T {
	drop := max(0, len(items)-limit)
	for drop < len(items) && now.Sub(at(items[drop])) > historyWindow {
		drop++
	}
	if drop == 0 {
		return items
	}
	kept := copy(items, items[drop:])
	clear(items[kept:])
	return items[:kept]
}

// monitorSummary is one value of GET /api/v1/summary. OK is true when the
// latest run of every check passed.
type monitorSummary struct {
	OK        bool     `json:"ok"`
	LatencyMS *float64 `json:"latency_ms,omitempty"`
	Passed    int      `json:"passed"`
	Total     int      `json:"total"`
}

// runView, checkHistoryView, readingView and historyView are the body of
// GET /api/v1/targets/{name}/history.
type runView struct {
	At        time.Time `json:"at"`
	OK        bool      `json:"ok"`
	LatencyMS *float64  `json:"latency_ms,omitempty"`
}

type checkHistoryView struct {
	Check string    `json:"check"`
	Error string    `json:"error,omitempty"`
	Runs  []runView `json:"runs"`
}

type readingView struct {
	At        time.Time          `json:"at"`
	Host      map[string]float64 `json:"host,omitempty"`
	Tailscale map[string]float64 `json:"tailscale,omitempty"`
}

type historyView struct {
	Now    time.Time          `json:"now"`
	Checks []checkHistoryView `json:"checks"`
	Stats  []readingView      `json:"stats"`
}

func latencyMS(run historyRun) *float64 {
	if !run.ok {
		return nil
	}
	ms := milliseconds(run.latency)
	return &ms
}

// milliseconds keeps the fraction, to a microsecond.
func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / float64(time.Millisecond/time.Microsecond)
}

// summary covers every monitor with a run in the window.
func (h *historyStore) summary() map[string]monitorSummary {
	out := map[string]monitorSummary{}
	if h == nil {
		return out
	}
	now := h.clock.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	for name, mon := range h.monitors {
		sum := monitorSummary{OK: true, LatencyMS: nil, Passed: 0, Total: 0}
		for _, chk := range mon.checks {
			chk.runs = recentRuns(chk.runs, now, historyMaxRuns)
			sum.add(chk.runs)
		}
		if sum.Total > 0 {
			out[name] = sum
		}
	}
	return out
}

func (s *monitorSummary) add(runs []historyRun) {
	if len(runs) == 0 {
		return
	}
	for _, run := range runs {
		s.Total++
		if run.ok {
			s.Passed++
		}
	}
	latest := latencyMS(runs[len(runs)-1])
	if latest == nil {
		s.OK = false
		return
	}
	if s.LatencyMS == nil || *latest > *s.LatencyMS {
		s.LatencyMS = latest
	}
}

// view is the history of one monitor, with its checks in configured order. It
// reports false when no monitor has that name.
func (h *historyStore) view(name string) (historyView, bool) {
	if h == nil {
		return historyView{}, false
	}
	now := h.clock.Now()
	h.mu.Lock()
	defer h.mu.Unlock()
	mon := h.monitors[name]
	if mon == nil {
		return historyView{}, false
	}
	out := historyView{Now: now, Checks: make([]checkHistoryView, 0, len(mon.target.Checks)), Stats: nil}
	for _, configured := range mon.target.Checks {
		out.Checks = append(out.Checks, mon.checkView(configured.String(), now))
	}
	mon.readings = recentReadings(mon.readings, now, historyMaxReadings)
	out.Stats = make([]readingView, len(mon.readings))
	for i := range mon.readings {
		r := &mon.readings[i]
		out.Stats[i] = readingView{
			At:        r.at,
			Host:      r.host.view(historyHostKeys()),
			Tailscale: r.tailscale.view(historyTailscaleKeys()),
		}
	}
	return out, true
}

func (m *monitorHistory) checkView(label string, now time.Time) checkHistoryView {
	out := checkHistoryView{Check: label, Error: "", Runs: []runView{}}
	chk := m.checks[label]
	if chk == nil {
		return out
	}
	chk.runs = recentRuns(chk.runs, now, historyMaxRuns)
	if len(chk.runs) == 0 {
		return out
	}
	out.Error = chk.err
	out.Runs = make([]runView, len(chk.runs))
	for i, run := range chk.runs {
		out.Runs[i] = runView{At: run.at, OK: run.ok, LatencyMS: latencyMS(run)}
	}
	return out
}
