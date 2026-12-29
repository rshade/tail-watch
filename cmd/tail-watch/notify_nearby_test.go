package main

import (
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func nearbyHarness(t *testing.T, nearby func(string, time.Time) *changeView) *notifyHarness {
	t.Helper()
	h := newHarness(t, harnessOpts{
		sinks: []SinkConfig{
			testSink("a"),
			testSink("b"),
		},
		stateDir: "",
		tags:     nil,
		intake:   0,
		scripts:  nil,
		clock:    nil,
	})
	h.n.nameChanges(nearby)
	h.start(t)
	return h
}

func nearbyOf(t *testing.T, call fakeCall) (EventType, string) {
	t.Helper()
	var body struct {
		Events []map[string]json.RawMessage `json:"events"`
	}
	if err := json.Unmarshal(call.Body, &body); err != nil || len(body.Events) != 1 {
		t.Fatalf("%d events, %v: %s", len(body.Events), err, call.Body)
	}
	var typ EventType
	if err := json.Unmarshal(body.Events[0]["type"], &typ); err != nil {
		t.Fatal(err)
	}
	return typ, string(body.Events[0]["nearby_change"])
}

func sampleNearby(at time.Time) *changeView {
	e := newChange(changeRoutes, at, "nyc-router")
	e.Removed = []string{"10.20.0.0/16"}
	return &changeView{changeEntry: e, Monitor: "nyc-router"}
}

// TestNearbyChangeInDownOnly covers a failure with a change before it: the
// lookup runs once from the start of the failure, both sinks say the same, and
// the recovery does not repeat it.
func TestNearbyChangeInDownOnly(t *testing.T) {
	t.Parallel()
	var starts []time.Time
	h := nearbyHarness(t, func(name string, start time.Time) *changeView {
		if name != "nyc-nas" {
			t.Errorf("looked up %q", name)
		}
		starts = append(starts, start)
		return sampleNearby(start.Add(-7 * time.Second))
	})
	down := downTransition(1, h.clock.Now())
	h.n.ObserveTransition(down)
	h.n.ObserveTransition(upTransition(2, h.clock.Now()))
	var said []string
	for _, name := range []string{"a", "b"} {
		eventually(t, func() bool { return h.sinks[name].callCount() == 2 })
		calls := h.sinks[name].snapshot()
		typ, near := nearbyOf(t, calls[0])
		if typ != EventDown || near == "" {
			t.Errorf("%s: %s with nearby change %q", name, typ, near)
		}
		said = append(said, near)
		if typ, near = nearbyOf(t, calls[1]); typ != EventRecovered || near != "" {
			t.Errorf("%s: %s with nearby change %q", name, typ, near)
		}
	}
	if said[0] != said[1] {
		t.Errorf("sinks disagree: %q", said)
	}
	if len(starts) != 1 || !starts[0].Equal(down.Since) {
		t.Errorf("looked up from %v, want once from %s", starts, down.Since)
	}
}

func TestNoNearbyChange(t *testing.T) {
	t.Parallel()
	h := nearbyHarness(t, func(string, time.Time) *changeView { return nil })
	h.n.ObserveTransition(downTransition(1, h.clock.Now()))
	eventually(t, func() bool { return h.sinks["a"].callCount() == 1 })
	if typ, near := nearbyOf(t, h.sinks["a"].snapshot()[0]); typ != EventDown || near != "" {
		t.Errorf("%s with nearby change %q", typ, near)
	}
}

func TestNearbyChangeOnEscalation(t *testing.T) {
	t.Parallel()
	h := nearbyHarness(t, func(_ string, start time.Time) *changeView { return sampleNearby(start) })
	warn := downTransition(1, h.clock.Now())
	warn.Target.Severity = SeverityWarn
	h.n.ObserveTransition(warn)
	page := downTransition(2, h.clock.Now())
	page.From = StateDown
	h.n.ObserveTransition(page)
	eventually(t, func() bool { return h.sinks["a"].callCount() == 3 })
	calls := h.sinks["a"].snapshot()
	if typ, near := nearbyOf(t, calls[1]); typ != EventRecovered || near != "" {
		t.Errorf("closing the first: %s with %q", typ, near)
	}
	if typ, near := nearbyOf(t, calls[2]); typ != EventDown || near == "" {
		t.Errorf("escalation: %s with %q", typ, near)
	}
}

// TestNearbyChangeSurvivesARestart covers an alert that is still queued when
// the collector restarts: the stored event is sent, not looked up again.
func TestNearbyChangeSurvivesARestart(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "state")
	sinks := []SinkConfig{testSink("a")}
	sinks[0].Queue = queueDisk
	opts := harnessOpts{sinks: sinks, stateDir: dir, tags: nil, intake: 0, scripts: nil, clock: nil}
	h := newHarness(t, opts)
	h.n.nameChanges(func(_ string, start time.Time) *changeView { return sampleNearby(start) })
	h.n.mu.Lock()
	opened := h.n.openDownLocked(downTransition(1, h.clock.Now()))
	h.n.commitLocked()
	h.n.mu.Unlock()
	if !opened {
		t.Fatal("no incident")
	}
	h = newHarness(t, opts)
	h.n.nameChanges(func(string, time.Time) *changeView {
		t.Error("looked up again")
		return nil
	})
	h.start(t)
	eventually(t, func() bool { return h.sinks["a"].callCount() > 0 })
	for _, call := range h.sinks["a"].snapshot() {
		if typ, near := nearbyOf(t, call); typ == EventDown {
			if near == "" {
				t.Error("the nearby change was lost")
			}
			return
		}
	}
	t.Error("the queued alert was not sent")
}

// TestAlertWithoutAReadableLog covers a change log that cannot be read: the
// alert goes out without the line.
func TestAlertWithoutAReadableLog(t *testing.T) {
	t.Parallel()
	c, clock, dir := changeFixture(t)
	c.log = slog.New(slog.DiscardHandler)
	c.write("nyc-nas", newChange(changeOffline, clock.Now(), "nas"))
	file := filepath.Join(dir, "nyc-nas", changesFile)
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(file, 0o700); err != nil {
		t.Fatal(err)
	}
	h := nearbyHarness(t, func(name string, start time.Time) *changeView { return c.nearby(name, "", start) })
	h.n.ObserveTransition(downTransition(1, h.clock.Now()))
	eventually(t, func() bool { return h.sinks["a"].callCount() == 1 })
	if typ, near := nearbyOf(t, h.sinks["a"].snapshot()[0]); typ != EventDown || near != "" {
		t.Errorf("%s with nearby change %q", typ, near)
	}
	if !c.failed.Load() {
		t.Error("the failed read was not reported")
	}
}
