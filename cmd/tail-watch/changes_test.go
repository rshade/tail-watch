package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/netip"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tstest"
	"tailscale.com/types/opt"
)

func TestChangeEntryFields(t *testing.T) {
	t.Parallel()
	var got []string
	for field := range reflect.TypeFor[changeEntry]().Fields() {
		got = append(got, strings.Split(field.Tag.Get("json"), ",")[0])
	}
	if want := "at node kind added removed expires expired from to gap"; strings.Join(got, " ") != want {
		t.Fatalf("changes.jsonl fields %v, want %s: read what may be stored first", got, want)
	}
}

func changePeer(edit func(*peerInfo)) *peerInfo {
	p := new(peerInfo)
	p.NodeID, p.Name, p.DNSName, p.HostName = 1, "nyc-router", "nyc-router.tailnet.ts.net", "secret-host"
	p.IPs = []netip.Addr{netip.MustParseAddr("100.64.0.7")}
	p.Routes = []netip.Prefix{netip.MustParsePrefix("10.20.0.0/16"), netip.MustParsePrefix("10.30.0.0/16")}
	p.Tags = []string{"tag:a", "tag:b"}
	p.Online = opt.NewBool(true)
	p.KeyExpiry = time.Date(2027, 6, 27, 1, 0, 0, 0, time.UTC)
	if edit != nil {
		edit(p)
	}
	return p
}

func TestDiffPeer(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 29, 14, 0, 0, 0, time.UTC)
	base := changePeer(nil)
	for _, tt := range []struct {
		name       string
		prev, next *peerInfo
		want       string
	}{
		{"same", base, changePeer(nil), ``},
		{"joined", nil, base, `"kind":"joined"`},
		{"left", base, nil, `"kind":"left"`},
		{"offline", base, changePeer(func(p *peerInfo) { p.Online = opt.NewBool(false) }), `"kind":"offline"`},
		{"unknown", base, changePeer(func(p *peerInfo) { p.Online = "" }), ``},
		{"known", changePeer(func(p *peerInfo) { p.Online = "" }), base, ``},
		{"order", base, changePeer(func(p *peerInfo) { slices.Reverse(p.Routes); slices.Reverse(p.Tags) }), ``},
		{"route", base, changePeer(func(p *peerInfo) { p.Routes = p.Routes[:1] }), `"kind":"routes","removed":["10.30.0.0/16"]`},
		{"tag", base, changePeer(func(p *peerInfo) { p.Tags = []string{"tag:a", "tag:c"} }),
			`"kind":"tags","added":["tag:c"],"removed":["tag:b"]`},
		{"key", base, changePeer(func(p *peerInfo) { p.KeyExpiry = p.KeyExpiry.AddDate(0, 0, 1) }), `"kind":"key","expires":"2027-06-28"`},
		{"key later today", base, changePeer(func(p *peerInfo) { p.KeyExpiry = at.Add(30 * time.Minute) }), `"kind":"key","expires":"2026-12-29"`},
		{"key expired now", base, changePeer(func(p *peerInfo) { p.KeyExpiry = at.Add(-time.Second) }),
			`"kind":"key","expires":"2026-12-29","expired":true`},
		{"key flag", base, changePeer(func(p *peerInfo) { p.Expired = true }), `"kind":"key","expires":"2027-06-27","expired":true`},
		{"no expiry", base, changePeer(func(p *peerInfo) { p.KeyExpiry = time.Time{} }), `"kind":"key"`},
		{"address", base, changePeer(func(p *peerInfo) { p.IPs = nil; p.HostName = "x" }), ``},
	} {
		got := ""
		if entries := diffPeer(tt.prev, tt.next, at); len(entries) > 0 {
			line, err := json.Marshal(entries[0])
			if err != nil || len(entries) != 1 {
				t.Fatalf("%s: %d entries, %v", tt.name, len(entries), err)
			}
			got = strings.TrimSuffix(
				strings.TrimPrefix(string(line), `{"at":"2026-12-29T14:00:00Z","node":"nyc-router",`),
				"}",
			)
		}
		if got != tt.want {
			t.Errorf("%s: %s, want %s", tt.name, got, tt.want)
		}
	}
}

func TestOnNode(t *testing.T) {
	t.Parallel()
	peer := changePeer(nil)
	for _, tt := range []struct {
		addr    string
		network Network
		want    bool
	}{
		{"nyc-router", NetworkTailnet, true},
		{"NYC-router.tailnet.ts.net.", NetworkTailnet, true},
		{"100.64.0.7", NetworkTailnet, true},
		{"secret-host", NetworkTailnet, false},
		{"10.20.0.5", NetworkTailnet, false},
		{"nyc-router", NetworkLocal, false},
	} {
		target := new(Target)
		target.Addr, target.Network = tt.addr, tt.network
		if got := onNode(target, peer, "tailnet.ts.net"); got != tt.want {
			t.Errorf("%s on %s: %v, want %v", tt.addr, tt.network, got, tt.want)
		}
	}
}

func changeFixture(t *testing.T, targets ...*Target) (*changeLog, *tstest.Clock, string) {
	t.Helper()
	dir := t.TempDir()
	clock := tstimeClock()
	c, err := newChangeLog(slog.New(slog.DiscardHandler), clock, dir, func() []*Target { return targets })
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.files.root.Close() })
	return c, clock, filepath.Join(dir, changesDir)
}

func drain(c *changeLog) {
	for {
		select {
		case write := <-c.queue:
			write()
		default:
			return
		}
	}
}

func changeTarget(name, addr string) *Target {
	target := new(Target)
	target.Name, target.Addr, target.Network = name, addr, NetworkTailnet
	return target
}

func kinds(entries []changeView) string {
	out := make([]string, len(entries))
	for i, e := range entries {
		out[i] = e.Node + ":" + e.Kind
	}
	return strings.Join(out, " ")
}

func TestChangeLog(t *testing.T) {
	t.Parallel()
	c, clock, dir := changeFixture(t, changeTarget("router", "nyc-router"), changeTarget("router-ui", "100.64.0.7"),
		changeTarget("nas", "10.20.0.5"))
	report := func(prev, next *peerInfo) {
		c.peersChanged(
			[]peerDelta{{prev: prev, next: next, suffix: "tailnet.ts.net", entries: diffPeer(prev, next, clock.Now())}},
		)
		drain(c)
	}
	base := changePeer(nil)
	lost := changePeer(func(p *peerInfo) { p.Routes = nil })
	report(base, lost)
	clock.Advance(time.Second)
	c.routerChanged("nas", "router", "")
	c.routerChanged("router-ui", "", "router")
	drain(c)
	clock.Advance(time.Second)
	phone := changePeer(func(p *peerInfo) { p.Name, p.DNSName, p.IPs = "phone", "phone.tailnet.ts.net", nil })
	report(phone, nil)

	if got := kinds(c.recent("nas", "", time.Time{})); got != "nas:router nyc-router:routes" {
		t.Errorf("nas after its router dropped the route: %q", got)
	}
	if got := c.recent("nas", "", time.Time{}); got[1].Monitor != "router" {
		t.Errorf("the router's change is named %q", got[1].Monitor)
	}
	if got := kinds(c.recent("router-ui", "router", time.Time{})); got != "nyc-router:routes" {
		t.Errorf("two monitors on one node: %q", got)
	}
	folders, err := os.ReadDir(dir)
	if err != nil || len(folders) != 3 {
		t.Errorf("folders %v %v", folders, err)
	}
	file := filepath.Join(dir, "router", changesFile)
	fi, err := os.Stat(file)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	if fi, err = os.Stat(filepath.Dir(file)); err != nil || fi.Mode().Perm() != 0o700 {
		t.Fatalf("%v %v", fi, err)
	}
	data, err := os.ReadFile(file)
	if err != nil || strings.Contains(string(data), "100.64") || strings.Contains(string(data), "secret-host") {
		t.Errorf("stored %s %v", data, err)
	}

	clock.Advance(changesWindow)
	if got := c.recent("nas", "router", time.Time{}); len(got) != 0 {
		t.Errorf("after a day: %v", got)
	}
	clock.Advance(changesKeep)
	c.routerChanged("nas", "router", "other")
	drain(c)
	c.prune()
	if folders, err = os.ReadDir(dir); err != nil || len(folders) != 1 {
		t.Errorf("after 30 days: %v %v", folders, err)
	}
	if got := kinds(c.recent("nas", "", time.Time{})); got != "nas:router" {
		t.Errorf("prune dropped a new line: %q", got)
	}
	c.forget("nas")
	if folders, err = os.ReadDir(dir); err != nil || len(folders) != 0 {
		t.Errorf("after forget: %v %v", folders, err)
	}
}

func TestChangeLogDropsWhenBehind(t *testing.T) {
	t.Parallel()
	c, _, _ := changeFixture(t, changeTarget("router", "nyc-router"))
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range changesQueue * 3 {
			c.routerChanged("router", "a", "b")
		}
	}()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("a full queue blocked the caller")
	}
}

// TestChangeLogIgnoresSharedNode covers a node shared in from another tailnet,
// whose owner picks a name that another monitor already has.
func TestChangeLogIgnoresSharedNode(t *testing.T) {
	t.Parallel()
	c, _, _ := changeFixture(t, changeTarget("nas", "nas"), changeTarget("theirs", "nas.other.ts.net"))
	p := newPresence(nil, nil, nil)
	p.onChange = c.peersChanged
	st := presenceStatus()
	st.CurrentTailnet = new(ipnstate.TailnetStatus)
	st.CurrentTailnet.MagicDNSSuffix = "tailnet.ts.net"
	p.apply(ipn.Notify{InitialStatus: st})
	for i, name := range []string{"nas.other.ts.net.", "nas.tailnet.ts.net."} {
		node := nycNode(true)
		node.ID, node.Name, node.ComputedName, node.Addresses = tailcfg.NodeID(50+i), name, name, nil
		p.apply(ipn.Notify{PeersChanged: []*tailcfg.Node{node}})
	}
	drain(c)
	if got := c.recent("nas", "", time.Time{}); len(got) != 1 || got[0].Node != "nas.tailnet.ts.net." {
		t.Errorf("nas holds %+v", got)
	}
	if got := c.recent("theirs", "", time.Time{}); len(got) != 1 {
		t.Errorf("a monitor on the shared node holds %+v", got)
	}
}

func TestFlappingRouterKeepsOtherChanges(t *testing.T) {
	t.Parallel()
	c, clock, _ := changeFixture(t, changeTarget("router", "nyc-router"), changeTarget("nas", "10.20.0.5"))
	c.routerChanged("nas", "other", "router")
	base, off := changePeer(nil), changePeer(func(p *peerInfo) { p.Online = opt.NewBool(false) })
	for range 40 {
		clock.Advance(time.Second)
		c.peersChanged(
			[]peerDelta{{prev: base, next: off, suffix: "tailnet.ts.net", entries: diffPeer(base, off, clock.Now())}},
		)
		base, off = off, base
	}
	drain(c)
	if got := kinds(c.recent("nas", "router", time.Time{})); !strings.Contains(got, "nas:router") {
		t.Errorf("flaps hid the monitor's own change: %s", got)
	}
}

// TestStartChanges covers a collector with the UI off, which records too, and
// the ones that must not.
func TestStartChanges(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name                         string
		ui, once, localOnly, noState bool
		want                         bool
	}{
		{"ui on", true, false, false, false, true},
		{"ui off", false, false, false, false, true},
		{"once", false, true, false, false, false},
		{"local only", false, false, true, false, false},
		{"no state_dir", false, false, false, true, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			a := historyApp(t, tt.ui, tt.once)
			a.cfg.Collector.LocalOnly = tt.localOnly
			dir := t.TempDir()
			if !tt.noState {
				a.cfg.Collector.StateDir = dir
			}
			a.presence, a.class = newPresence(nil, nil, nil), new(classifier)
			a.startChanges(t.Context(), newRuntimeRegistry(t.Context(), a, nil))
			_, err := os.Stat(filepath.Join(dir, changesDir))
			if got := a.changes != nil; got != tt.want || (err == nil) != tt.want ||
				(a.presence.onChange != nil) != tt.want {
				t.Errorf("recording = %v, folder %v, want %v", got, err, tt.want)
			}
		})
	}
}

func TestBadFolderNameIsNotAWriteFailure(t *testing.T) {
	t.Parallel()
	c, _, _ := changeFixture(t, changeTarget(".", "nas"), changeTarget(strings.Repeat("a", 300), "nas"))
	c.routerChanged(".", "a", "b")
	c.routerChanged(strings.Repeat("a", 300), "a", "b")
	drain(c)
	if c.failed.Load() {
		t.Error("a name that cannot be a folder used up the write warning")
	}
}

// TestFlapsKeepTheChangeBeforeTheFailure covers a node that goes offline, takes
// its monitor down and then flaps while the monitor stays down.
func TestFlapsKeepTheChangeBeforeTheFailure(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{changeOffline, changeRoutes} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			c, clock, _ := changeFixture(t, changeTarget("nas", "nas"))
			c.write("nas", newChange(changeTags, clock.Now(), "nas"))
			clock.Advance(time.Minute)
			cause := newChange(kind, clock.Now(), "nas")
			c.write("nas", cause)
			clock.Advance(5 * time.Second)
			down := clock.Now()
			for range 120 {
				clock.Advance(time.Second)
				c.write("nas", newChange(kind, clock.Now(), "nas"))
			}
			got := c.recent("nas", "", down)
			if len(got) > changesMax {
				t.Errorf("%d entries, want at most %d", len(got), changesMax)
			}
			has := func(want changeEntry) bool {
				return slices.ContainsFunc(
					got,
					func(e changeView) bool { return e.At.Equal(want.At) && e.Kind == want.Kind },
				)
			}
			if !has(cause) {
				t.Errorf("the change before the failure is gone: %s", kinds(got))
			}
			if !strings.Contains(kinds(got), changeTags) {
				t.Errorf("repeats pushed out another kind of change: %s", kinds(got))
			}
		})
	}
}

func TestChangeNeverStoresANodeKey(t *testing.T) {
	t.Parallel()
	if got := newChange(changeOffline, time.Now(), "nodekey:0123456789abcdef").Node; strings.Contains(got, "nodekey") {
		t.Errorf("stored %q", got)
	}
	if got := newChange(changeOffline, time.Now(), "").Node; got != "unnamed node" {
		t.Errorf("a node without a name is stored as %q", got)
	}
}

func TestNearbyChange(t *testing.T) {
	t.Parallel()
	type change struct {
		node, kind string
		after      time.Duration
	}
	const late = 14 * time.Second
	for _, tt := range []struct {
		name    string
		changes []change
		want    *change
	}{
		{"nothing", nil, nil},
		{
			"closest before",
			[]change{{"router", changeTags, -10 * time.Minute}, {"router", changeRoutes, -7 * time.Second}},
			&change{"router", changeRoutes, -7 * time.Second},
		},
		{"same moment", []change{{"nas", changeTags, 0}}, &change{"nas", changeTags, 0}},
		{
			"15 minutes before",
			[]change{{"nas", changeTags, -changesNearby}},
			&change{"nas", changeTags, -changesNearby},
		},
		{"longer before", []change{{"nas", changeTags, -changesNearby - time.Second}}, nil},
		{"offline late", []change{{"nas", changeOffline, late}}, &change{"nas", changeOffline, late}},
		{"router offline late", []change{{"router", changeOffline, late}}, &change{"router", changeOffline, late}},
		{
			"closer change before",
			[]change{{"router", changeRoutes, -7 * time.Second}, {"router", changeOffline, late}},
			&change{"router", changeRoutes, -7 * time.Second},
		},
		{
			"older change before",
			[]change{{"nas", changeTags, -10 * time.Minute}, {"nas", changeOffline, late}},
			&change{"nas", changeOffline, late},
		},
		{
			"change before out of range",
			[]change{{"nas", changeTags, -time.Hour}, {"nas", changeOffline, late}},
			&change{"nas", changeOffline, late},
		},
		{
			"tie",
			[]change{{"nas", changeTags, -late}, {"nas", changeOffline, late}},
			&change{"nas", changeTags, -late},
		},
		{
			"closest of two late reports",
			[]change{{"router", changeOffline, late}, {"nas", changeOffline, 2 * late}},
			&change{"router", changeOffline, late},
		},
		{"back online", []change{{"nas", changeOffline, late}, {"nas", changeOnline, late + 5*time.Second}}, nil},
		{
			"back online after the limit",
			[]change{{"nas", changeOffline, late}, {"nas", changeOnline, time.Hour}},
			nil,
		},
		{
			"another node back online",
			[]change{{"router", changeOffline, late}, {"nas", changeOnline, 2 * late}},
			&change{"router", changeOffline, late},
		},
		{
			"online, then offline",
			[]change{{"nas", changeOnline, time.Second}, {"nas", changeOffline, late}},
			&change{"nas", changeOffline, late},
		},
		{
			"other late changes",
			[]change{
				{"router", changeRoutes, 5 * time.Second},
				{"nas", changeTags, 5 * time.Second},
				{"nas", changeLeft, 5 * time.Second},
				{"nas", changeOnline, 5 * time.Second},
			},
			nil,
		},
		{
			"2 minutes late",
			[]change{{"nas", changeOffline, changesLate}},
			&change{"nas", changeOffline, changesLate},
		},
		{"later than that", []change{{"nas", changeOffline, changesLate + time.Second}}, nil},
	} {
		c, clock, _ := changeFixture(t)
		down := clock.Now()
		for _, ch := range tt.changes {
			c.write(ch.node, newChange(ch.kind, down.Add(ch.after), ch.node))
		}
		var got *change
		if near := c.nearby("nas", "router", down); near != nil {
			got = &change{near.Monitor, near.Kind, near.At.Sub(down)}
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// TestNearbyChangeOfALostRouter covers the usual outage: the router drops the
// route, and the learner then finds no router for the device.
func TestNearbyChangeOfALostRouter(t *testing.T) {
	t.Parallel()
	c, clock, _ := changeFixture(t, changeTarget("nas", "10.20.0.5"))
	lost := newChange(changeRoutes, clock.Now(), "router")
	lost.Removed = []string{"10.20.0.0/16"}
	c.write("router", lost)
	clock.Advance(7 * time.Second)
	down := clock.Now()
	clock.Advance(20 * time.Second)
	c.routerChanged("nas", "router", "")
	drain(c)
	if got := c.nearby("nas", "", down); got == nil || got.Monitor != "router" || got.Kind != changeRoutes {
		t.Errorf("nearby %+v", got)
	}
}

func TestChangeWithControlCharacters(t *testing.T) {
	t.Parallel()
	c, clock, _ := changeFixture(t)
	c.write(
		"nas",
		newChange(changeOffline, clock.Now(), "a\n{\"at\":1}\x00"),
		newChange(changeOnline, clock.Now(), "b"),
	)
	if got := c.recent("nas", "", time.Time{}); len(got) != 2 {
		t.Errorf("%d entries, want 2: %+v", len(got), got)
	}
}

func TestFailedWriteWarnsOnceADay(t *testing.T) {
	t.Parallel()
	c, clock, dir := changeFixture(t)
	var logs bytes.Buffer
	c.log = slog.New(slog.NewTextHandler(&logs, nil))
	if err := os.WriteFile(filepath.Join(dir, "nas"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		c.write("nas", newChange(changeOffline, clock.Now(), "secret-node"))
	}
	if n := strings.Count(
		logs.String(),
		"change log failed",
	); n != 1 ||
		strings.Contains(logs.String(), "secret-node") {
		t.Errorf("logged %d times: %s", n, logs.String())
	}
	c.prune()
	c.write("nas", newChange(changeOffline, clock.Now(), "secret-node"))
	if n := strings.Count(logs.String(), "change log failed"); n != 2 {
		t.Errorf("logged %d times after a day", n)
	}
}

// TestChangeLogPrunesDaily covers the running goroutine: once at startup, then
// once a day.
func TestChangeLogPrunesDaily(t *testing.T) {
	t.Parallel()
	c, _, dir := changeFixture(t)
	clock := newCountingClock()
	c.clock = clock
	folder := filepath.Join(dir, "nas")
	old := newChange(changeOffline, clock.Now().Add(-changesKeep-time.Hour), "nas")
	gone := func() bool {
		_, err := os.Stat(folder)
		return os.IsNotExist(err)
	}
	c.write("nas", old)
	go c.run(t.Context())
	eventually(t, gone)
	c.write("nas", old)
	clock.Advance(changesPruneEach)
	eventually(t, gone)
}

// TestPruneDoesNotHoldBackAnAlert covers a failure during the daily prune: the
// alert reads its monitor's changes between two folders, not after the last.
func TestPruneDoesNotHoldBackAnAlert(t *testing.T) {
	t.Parallel()
	c, clock, _ := changeFixture(t)
	const folders = 8
	for i := range folders {
		c.write(fmt.Sprintf("nas-%d", i), newChange(changeOffline, clock.Now(), "nas"))
	}
	read := make(chan struct{})
	seen := 0
	if err := c.files.prune(func([]byte) bool {
		if seen++; seen == 1 {
			go func() {
				defer close(read)
				_, _ = c.files.read("nas-0")
			}()
		}
		// A waiting reader is served once it has waited a millisecond.
		time.Sleep(5 * time.Millisecond)
		if seen == folders {
			select {
			case <-read:
			case <-time.After(5 * time.Second):
				t.Error("a read waited for the whole prune")
			}
		}
		return true
	}); err != nil {
		t.Fatal(err)
	}
}

func TestDeleteWhileStopping(t *testing.T) {
	t.Parallel()
	c, clock, dir := changeFixture(t)
	c.write("nas", newChange(changeOffline, clock.Now(), "nas"))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	c.run(ctx)
	if got := c.nearby("nas", "", clock.Now()); got == nil {
		t.Error("an alert sent while stopping lost its nearby change")
	}
	c.forget("nas")
	if _, err := os.Stat(filepath.Join(dir, "nas")); !os.IsNotExist(err) {
		t.Errorf("a delete while stopping left the changes: %v", err)
	}
}

func TestChangeLogCreatesTheStateDirectory(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "new", "state")
	c, err := newChangeLog(slog.New(slog.DiscardHandler), tstimeClock(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.files.root.Close() })
	if fi, statErr := os.Stat(dir); statErr != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("%v %v", fi, statErr)
	}
}

func BenchmarkDiffManyRoutes(b *testing.B) {
	p := changePeer(func(p *peerInfo) {
		p.Routes = nil
		for i := range 10000 {
			p.Routes = append(p.Routes, netip.PrefixFrom(netip.AddrFrom4([4]byte{10, byte(i >> 8), byte(i), 0}), 24))
		}
	})
	for b.Loop() {
		diffPeer(p, p, time.Time{})
	}
}

// TestTwoChangesInOneMillisecond keeps both, and still lists a change once when
// two monitors on one node hold it.
func TestTwoChangesInOneMillisecond(t *testing.T) {
	t.Parallel()
	c, clock, _ := changeFixture(t)
	first := newChange(changeRoutes, clock.Now(), "nyc-router")
	first.Removed = []string{"10.1.0.0/16"}
	second := newChange(changeRoutes, clock.Now().Add(time.Microsecond), "nyc-router")
	second.Removed = []string{"10.2.0.0/16"}
	c.write("nas", first, second)
	c.write("nyc-router", first, second)
	got := c.around("nas", "nyc-router", clock.Now().Add(-time.Hour))
	if len(got) != 2 || got[0].Removed[0] != "10.2.0.0/16" || got[1].Removed[0] != "10.1.0.0/16" {
		t.Errorf("got %v", got)
	}
}
