package main

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
	"net/netip"
	"slices"
	"strings"
	"time"

	"github.com/prometheus/common/expfmt"
	"github.com/prometheus/common/model"
	"tailscale.com/ipn/ipnstate"
)

const (
	metricCPUSeconds = "node_cpu_seconds_total"
	metricMemTotal   = "node_memory_MemTotal_bytes"
	metricMemAvail   = "node_memory_MemAvailable_bytes"
	metricFSSize     = "node_filesystem_size_bytes"
	metricFSAvail    = "node_filesystem_avail_bytes"
	metricBootTime   = "node_boot_time_seconds"
	metricNodeTime   = "node_time_seconds"
	metricNetRx      = "node_network_receive_bytes_total"
	metricNetTx      = "node_network_transmit_bytes_total"
	metricForwarding = "node_netstat_Ip_Forwarding"
	metricConntrack  = "node_nf_conntrack_entries"
	metricConnLimit  = "node_nf_conntrack_entries_limit"

	metricTSInBytes  = "tailscaled_inbound_bytes_total"
	metricTSOutBytes = "tailscaled_outbound_bytes_total"
	metricTSInDrops  = "tailscaled_inbound_dropped_packets_total"
	metricTSOutDrops = "tailscaled_outbound_dropped_packets_total"
	metricTSAdvert   = "tailscaled_advertised_routes"
	metricTSApproved = "tailscaled_approved_routes"
	metricTSHealth   = "tailscaled_health_messages"

	percentScale = 100

	cpuModeIdle   = "idle"
	cpuModeIOWait = "iowait"
	rootMount     = "/"
	rootFSName    = "rootfs"
	loopbackDev   = "lo"

	pathDirectIPv4    = "direct_ipv4"
	pathDirectIPv6    = "direct_ipv6"
	pathPeerRelayIPv4 = "peer_relay_ipv4"
	pathPeerRelayIPv6 = "peer_relay_ipv6"

	dropReasonACL   = "acl"
	dropReasonError = "error"
	healthWarning   = "warning"
	forwardingOn    = 1
)

// rateKind is how a rate is published. rateWait is the first interval and
// encodes as JSON null, which the UI draws as an ellipsis. rateAbsent omits
// the figure: the metric is missing, or a counter went backwards. rateValue
// is a number, and zero means the counter was idle.
type rateKind int

const (
	rateAbsent rateKind = iota
	rateWait
	rateValue
)

type series struct {
	name   string
	labels map[string]string
	value  float64
}

// scrape is one exporter body. families records a metric name that had at
// least one sample, which is how a missing label differs from a missing metric.
type scrape struct {
	at       time.Time
	series   []series
	families map[string]bool
}

type seriesDelta struct {
	labels map[string]string
	delta  float64
}

// parseExposition reads a Prometheus text body. A body that is not text
// returns an error. An empty body is an empty scrape. NaN and infinite samples
// are valid text but not valid JSON, so they are treated as missing. The parser
// can panic on a malformed body, which must not end the collector, so a panic
// is returned as an error.
func parseExposition(r io.Reader, at time.Time) (_ scrape, err error) {
	defer func() {
		if p := recover(); p != nil {
			err = fmt.Errorf("parsing metrics: %v", p)
		}
	}()
	dec := expfmt.SampleDecoder{
		Dec:  expfmt.NewDecoder(r, expfmt.FmtText),
		Opts: &expfmt.DecodeOptions{Timestamp: 0},
	}
	out := scrape{at: at, series: nil, families: map[string]bool{}}
	for {
		var vec model.Vector
		decodeErr := dec.Decode(&vec)
		if errors.Is(decodeErr, io.EOF) {
			return out, nil
		}
		if decodeErr != nil {
			return scrape{}, decodeErr
		}
		for _, sample := range vec {
			name := string(sample.Metric[model.MetricNameLabel])
			value := float64(sample.Value)
			if name == "" || math.IsNaN(value) || math.IsInf(value, 0) {
				continue
			}
			labels := make(map[string]string, len(sample.Metric))
			for key, label := range sample.Metric {
				if key == model.MetricNameLabel {
					continue
				}
				labels[string(key)] = string(label)
			}
			out.families[name] = true
			out.series = append(out.series, series{name: name, labels: labels, value: value})
		}
	}
}

func seriesID(s series) string {
	keys := slices.Sorted(maps.Keys(s.labels))
	var b strings.Builder
	b.WriteString(s.name)
	for _, key := range keys {
		b.WriteByte(0)
		b.WriteString(key)
		b.WriteByte('=')
		b.WriteString(s.labels[key])
	}
	return b.String()
}

func acceptSeries(s series, want func(series) bool) bool {
	return want == nil || want(s)
}

// increases is the per-series change of one metric between prev and cur.
// A series that exists only in cur is left out, and when that leaves none the
// increase is absent rather than zero. One decrease makes it unusable.
func increases(prev *scrape, cur scrape, name string, want func(series) bool) ([]seriesDelta, float64, rateKind) {
	if !cur.families[name] {
		return nil, 0, rateAbsent
	}
	if prev == nil || !prev.families[name] {
		return nil, 0, rateWait
	}
	dt := cur.at.Sub(prev.at).Seconds()
	if dt <= 0 {
		return nil, 0, rateAbsent
	}
	prevBy := map[string]float64{}
	for _, s := range prev.series {
		if s.name == name && acceptSeries(s, want) {
			prevBy[seriesID(s)] = s.value
		}
	}
	var deltas []seriesDelta
	decreased, unmatched := false, false
	for _, s := range cur.series {
		if s.name != name || !acceptSeries(s, want) {
			continue
		}
		old, ok := prevBy[seriesID(s)]
		if !ok {
			unmatched = true
			continue
		}
		delta := s.value - old
		if delta < 0 {
			decreased = true
			continue
		}
		deltas = append(deltas, seriesDelta{labels: s.labels, delta: delta})
	}
	if decreased || (unmatched && len(deltas) == 0) {
		return nil, 0, rateAbsent
	}
	return deltas, dt, rateValue
}

func sumDeltas(deltas []seriesDelta) float64 {
	var sum float64
	for _, d := range deltas {
		sum += d.delta
	}
	return sum
}

// putRate records a rate that is not a number yet. A wait encodes as null.
// An absent rate leaves the key out.
func putRate(dst map[string]any, key string, kind rateKind) {
	if kind == rateWait {
		dst[key] = nil
	}
}

func oneGauge(s scrape, name string, want func(series) bool) (float64, bool) {
	for _, ser := range s.series {
		if ser.name == name && acceptSeries(ser, want) {
			return ser.value, true
		}
	}
	return 0, false
}

func deriveHost(prev *scrape, cur scrape) map[string]any {
	out := map[string]any{}
	putCPU(out, prev, cur)
	putMem(out, cur)
	putDisk(out, cur)
	putUptime(out, cur)
	putNet(out, prev, cur)
	putForwarding(out, cur)
	putConntrack(out, cur)
	return out
}

func putCPU(out map[string]any, prev *scrape, cur scrape) {
	deltas, _, kind := increases(prev, cur, metricCPUSeconds, nil)
	if kind != rateValue {
		putRate(out, "cpu_percent", kind)
		return
	}
	var busy, total float64
	for _, d := range deltas {
		total += d.delta
		mode := d.labels["mode"]
		if mode != cpuModeIdle && mode != cpuModeIOWait {
			busy += d.delta
		}
	}
	if total == 0 {
		return
	}
	out["cpu_percent"] = percentScale * busy / total
}

func putMem(out map[string]any, cur scrape) {
	total, okT := oneGauge(cur, metricMemTotal, nil)
	avail, okA := oneGauge(cur, metricMemAvail, nil)
	if !okT || !okA || total <= 0 {
		return
	}
	out["mem_percent"] = percentScale * (total - avail) / total
}

type fsCand struct {
	device string
	fstype string
	size   float64
	avail  float64
	hasSz  bool
	hasAv  bool
}

func putDisk(out map[string]any, cur scrape) {
	by := map[string]*fsCand{}
	for _, ser := range cur.series {
		if ser.labels["mountpoint"] != rootMount {
			continue
		}
		switch ser.name {
		case metricFSSize, metricFSAvail:
		default:
			continue
		}
		id := seriesID(series{name: "", labels: ser.labels, value: 0})
		cand := by[id]
		if cand == nil {
			cand = &fsCand{
				device: ser.labels["device"], fstype: ser.labels["fstype"],
				size: 0, avail: 0, hasSz: false, hasAv: false,
			}
			by[id] = cand
		}
		if ser.name == metricFSSize {
			cand.size = ser.value
			cand.hasSz = true
		} else {
			cand.avail = ser.value
			cand.hasAv = true
		}
	}
	var cands []fsCand
	for _, cand := range by {
		if cand.hasSz && cand.hasAv && cand.size > 0 {
			cands = append(cands, *cand)
		}
	}
	cands = dropRootFS(cands)
	if len(cands) == 0 {
		return
	}
	best := cands[0]
	for _, cand := range cands[1:] {
		if cand.size > best.size {
			best = cand
		}
	}
	out["disk_percent"] = percentScale * (best.size - best.avail) / best.size
}

func dropRootFS(cands []fsCand) []fsCand {
	if len(cands) <= 1 {
		return cands
	}
	kept := make([]fsCand, 0, len(cands))
	for _, cand := range cands {
		if cand.device == rootFSName || cand.fstype == rootFSName {
			continue
		}
		kept = append(kept, cand)
	}
	if len(kept) == 0 {
		return cands
	}
	return kept
}

func putUptime(out map[string]any, cur scrape) {
	boot, ok := oneGauge(cur, metricBootTime, nil)
	if !ok {
		return
	}
	if now, okNow := oneGauge(cur, metricNodeTime, nil); okNow {
		out["uptime_secs"] = now - boot
		return
	}
	if cur.at.IsZero() {
		return
	}
	out["uptime_secs"] = float64(cur.at.Unix()) - boot
}

func putNet(out map[string]any, prev *scrape, cur scrape) {
	putBitRate(out, prev, cur, "net_in_bps", metricNetRx)
	putBitRate(out, prev, cur, "net_out_bps", metricNetTx)
}

func putBitRate(out map[string]any, prev *scrape, cur scrape, key, metric string) {
	deltas, dt, kind := increases(prev, cur, metric, func(s series) bool {
		return !skippedNetDevice(s.labels["device"])
	})
	if kind != rateValue {
		putRate(out, key, kind)
		return
	}
	out[key] = sumDeltas(deltas) * bitsPerByte / dt
}

func skippedNetDevice(name string) bool {
	switch {
	case name == loopbackDev:
		return true
	case strings.HasPrefix(name, "tailscale"), strings.HasPrefix(name, "docker"),
		strings.HasPrefix(name, "veth"), strings.HasPrefix(name, "br-"):
		return true
	default:
		return false
	}
}

func putForwarding(out map[string]any, cur scrape) {
	value, ok := oneGauge(cur, metricForwarding, nil)
	if !ok {
		return
	}
	out["ip_forwarding"] = value == forwardingOn
}

func putConntrack(out map[string]any, cur scrape) {
	entries, okE := oneGauge(cur, metricConntrack, nil)
	limit, okL := oneGauge(cur, metricConnLimit, nil)
	if !okE || !okL || limit <= 0 {
		return
	}
	out["conntrack_percent"] = percentScale * entries / limit
}

func deriveTailscale(prev *scrape, cur scrape) map[string]any {
	out := map[string]any{}
	putBitRate(out, prev, cur, "in_bps", metricTSInBytes)
	putBitRate(out, prev, cur, "out_bps", metricTSOutBytes)
	putPathPercent(out, prev, cur)
	putDropRate(out, prev, cur, "acl_drops_per_sec", metricTSInDrops, dropReasonACL)
	putDropRate(out, prev, cur, "send_errors_per_sec", metricTSOutDrops, dropReasonError)
	putGauge(out, cur, "advertised_routes", metricTSAdvert)
	putGauge(out, cur, "approved_routes", metricTSApproved)
	putHealth(out, cur)
	return out
}

func putPathPercent(out map[string]any, prev *scrape, cur scrape) {
	inThere := cur.families[metricTSInBytes]
	outThere := cur.families[metricTSOutBytes]
	if !inThere && !outThere {
		return
	}
	var deltas []seriesDelta
	for _, name := range []string{metricTSInBytes, metricTSOutBytes} {
		if !cur.families[name] {
			continue
		}
		part, _, kind := increases(prev, cur, name, nil)
		if kind != rateValue {
			putRate(out, "path_percent", kind)
			return
		}
		deltas = append(deltas, part...)
	}
	var direct, derp, relay float64
	for _, d := range deltas {
		switch d.labels["path"] {
		case pathDirectIPv4, pathDirectIPv6:
			direct += d.delta
		case pathDERP:
			derp += d.delta
		case pathPeerRelayIPv4, pathPeerRelayIPv6:
			relay += d.delta
		}
	}
	total := direct + derp + relay
	pct := map[string]float64{pathDirect: 0, pathDERP: 0, pathRelay: 0}
	if total > 0 {
		pct[pathDirect] = percentScale * direct / total
		pct[pathDERP] = percentScale * derp / total
		pct[pathRelay] = percentScale * relay / total
	}
	out["path_percent"] = pct
}

func putDropRate(out map[string]any, prev *scrape, cur scrape, key, metric, reason string) {
	deltas, dt, kind := increases(prev, cur, metric, func(s series) bool {
		return s.labels["reason"] == reason
	})
	if kind != rateValue {
		putRate(out, key, kind)
		return
	}
	out[key] = sumDeltas(deltas) / dt
}

func putGauge(out map[string]any, cur scrape, key, metric string) {
	value, ok := oneGauge(cur, metric, nil)
	if !ok {
		return
	}
	out[key] = value
}

func putHealth(out map[string]any, cur scrape) {
	if !cur.families[metricTSHealth] {
		return
	}
	value, ok := oneGauge(cur, metricTSHealth, func(s series) bool {
		return s.labels["type"] == healthWarning
	})
	if !ok {
		value = 0
	}
	out["health_warnings"] = value
}

// nodeFigures is the LocalAPI view of one peer. PrimaryRoutes is an empty
// slice when the peer is primary for nothing, so JSON encodes [] and not null.
type nodeFigures struct {
	OS            string   `json:"os"`
	Path          string   `json:"path"`
	KeyExpiry     string   `json:"key_expiry,omitempty"`
	PrimaryRoutes []string `json:"primary_routes"`
}

func nodeViewFrom(ps *ipnstate.PeerStatus) (nodeFigures, bool) {
	if ps == nil {
		return nodeFigures{}, false
	}
	expiry := ""
	if ps.KeyExpiry != nil && !ps.KeyExpiry.IsZero() {
		expiry = ps.KeyExpiry.UTC().Format(time.RFC3339)
	}
	routes := make([]string, 0)
	if ps.PrimaryRoutes != nil {
		for i := range ps.PrimaryRoutes.Len() {
			routes = append(routes, ps.PrimaryRoutes.At(i).String())
		}
	}
	return nodeFigures{
		OS:            ps.OS,
		Path:          peerPath(ps),
		KeyExpiry:     expiry,
		PrimaryRoutes: routes,
	}, true
}

// peerPath reports the path from this collector: direct, peer relay, a DERP
// region, or idle. An active peer with a current address is direct even when
// a relay is also set. An inactive peer is idle: Relay is then only its home
// region, not a path in use.
func peerPath(ps *ipnstate.PeerStatus) string {
	if !ps.Active {
		return "idle"
	}
	if ps.CurAddr != "" {
		return pathDirect
	}
	if ps.PeerRelay != "" {
		return "peer relay"
	}
	if ps.Relay != "" {
		return "DERP " + ps.Relay
	}
	return "idle"
}

// peerWithIP returns the peer, including Self, whose own Tailscale address
// is ip. A subnet route does not match: the router is a different target.
func peerWithIP(st *ipnstate.Status, ip netip.Addr) *ipnstate.PeerStatus {
	if st == nil {
		return nil
	}
	ip = ip.Unmap()
	if st.Self != nil && tailscaleIP(st.Self.TailscaleIPs, ip) {
		return st.Self
	}
	for _, ps := range st.Peer {
		if ps != nil && tailscaleIP(ps.TailscaleIPs, ip) {
			return ps
		}
	}
	return nil
}

func tailscaleIP(ips []netip.Addr, want netip.Addr) bool {
	for _, ip := range ips {
		if ip.Unmap() == want {
			return true
		}
	}
	return false
}

// dropNonFinite removes figures that overflowed while being derived. JSON
// cannot carry them, and one would break the response for every target.
func dropNonFinite(part map[string]any) {
	finite := func(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
	maps.DeleteFunc(part, func(_ string, value any) bool {
		switch v := value.(type) {
		case float64:
			return !finite(v)
		case map[string]float64:
			for _, share := range v {
				if !finite(share) {
					return true
				}
			}
		}
		return false
	})
}
