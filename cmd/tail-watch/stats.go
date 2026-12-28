package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"tailscale.com/ipn/ipnstate"
	"tailscale.com/net/tsaddr"
	"tailscale.com/tstime"
)

// statsKind names an exporter a target can list under stats.
type statsKind string

const (
	statsNodeExporter statsKind = "node_exporter"
	statsTailscale    statsKind = "tailscale"

	nodeExporterPort     = 9100
	tailscaleMetricsPort = 5252
	minStatsPort         = 1
	maxStatsPort         = 65535

	statsInterval     = 15 * time.Second
	statsReadTimeout  = 5 * time.Second
	statsMaxBody      = 8 << 20
	statsMaxLines     = 100_000
	statsMaxLabels    = 64
	statsConcurrency  = 8
	metricsPath       = "/metrics"
	nodeMetricPrefix  = "node_"
	tsMetricPrefix    = "tailscaled_"
	logStatsDown      = "stats source unavailable"
	logStatsRecovered = "stats source recovered"
	logStatsUIOff     = "stats are configured but the UI is off; not reading them"

	statsReasonTimeout      = "timeout"
	statsReasonRefused      = "refused"
	statsReasonUnreachable  = "unreachable"
	statsReasonUnresolved   = "unresolved"
	statsReasonNotTailscale = "not_tailscale"
	statsReasonHTTPStatus   = "http_status"
	statsReasonTooLarge     = "too_large"
	statsReasonNotMetrics   = "not_metrics"
)

// statsSource is one configured exporter. String returns the text from the
// config file, including an explicit port, so the API can show it unchanged.
type statsSource struct {
	Kind statsKind
	Port int
	raw  string
}

// String returns the stats source as it was written in the config.
func (s statsSource) String() string { return s.raw }

// statsNames is the configured source list for the monitor API. Nil when
// the target lists none, so the field is omitted.
func statsNames(sources []statsSource) []string {
	if len(sources) == 0 {
		return nil
	}
	out := make([]string, len(sources))
	for i, src := range sources {
		out[i] = src.String()
	}
	return out
}

// targetsHaveStats reports whether any target lists an exporter.
func targetsHaveStats(cfg *Config) bool {
	if cfg == nil {
		return false
	}
	for i := range cfg.Targets {
		if len(cfg.Targets[i].Stats) > 0 {
			return true
		}
	}
	return false
}

// parseStatsSource accepts node_exporter, node_exporter:<port>, and tailscale.
func parseStatsSource(s string) (statsSource, error) {
	raw := strings.TrimSpace(s)
	kindStr, portPart, hasPort := strings.Cut(raw, ":")
	kindStr = strings.TrimSpace(kindStr)
	portPart = strings.TrimSpace(portPart)
	kind := statsKind(kindStr)
	switch kind {
	case statsNodeExporter:
		port := nodeExporterPort
		if hasPort {
			parsed, err := parseStatsPort(kind, portPart)
			if err != nil {
				return statsSource{}, err
			}
			port = parsed
		}
		return statsSource{Kind: kind, Port: port, raw: raw}, nil
	case statsTailscale:
		if hasPort {
			return statsSource{}, errors.New("tailscale does not take a port")
		}
		return statsSource{Kind: kind, Port: tailscaleMetricsPort, raw: raw}, nil
	default:
		return statsSource{}, fmt.Errorf(
			"unknown stats source %q; accepted sources are %s and %s",
			raw, statsNodeExporter, statsTailscale,
		)
	}
}

func parseStatsPort(kind statsKind, portPart string) (int, error) {
	port, err := strconv.Atoi(portPart)
	if err != nil || port < minStatsPort || port > maxStatsPort {
		return 0, fmt.Errorf("invalid %s port %q", kind, portPart)
	}
	return port, nil
}

// resolveStats records t.Stats. An empty list leaves it unset. Each problem
// names targets[i].stats[j].
func resolveStats(errs *[]error, loc string, raw []string, t *Target, localOnly bool) {
	seen := make(map[statsKind]string)
	for j, item := range raw {
		where := fmt.Sprintf("%s.stats[%d]: target %s", loc, j, targetLabel(*t))
		if localOnly {
			*errs = append(*errs, fmt.Errorf("%s: stats is not valid in local-only mode", where))
		}
		src, err := parseStatsSource(item)
		if err != nil {
			*errs = append(*errs, fmt.Errorf("%s: %w", where, err))
			continue
		}
		if first, dup := seen[src.Kind]; dup {
			*errs = append(*errs, fmt.Errorf("%s: duplicate stats source %q (already %q)", where, src.String(), first))
			continue
		}
		seen[src.Kind] = src.String()
		if placeErr := statsPlacementError(src, t); placeErr != nil {
			*errs = append(*errs, fmt.Errorf("%s: %w", where, placeErr))
		}
		t.Stats = append(t.Stats, src)
	}
}

// statsPlacementError rejects tailscale where tailscaled will not serve
// metrics: a local-network target, or a literal address that is not a
// Tailscale IP. A DNS name is allowed; it is resolved later.
func statsPlacementError(src statsSource, t *Target) error {
	if src.Kind != statsTailscale {
		return nil
	}
	var problems []error
	if t.Network == NetworkLocal {
		problems = append(problems, errors.New(
			"tailscale is not valid for network local; "+
				"tailscaled serves metrics only on the node's own Tailscale address",
		))
	}
	addr := strings.TrimSpace(t.Addr)
	if ip, err := netip.ParseAddr(addr); err == nil && !tsaddr.IsTailscaleIP(ip.Unmap()) {
		problems = append(problems, fmt.Errorf(
			"tailscale stats require the node's Tailscale address, not non-Tailscale IP %q",
			t.Addr,
		))
	}
	return errors.Join(problems...)
}

// statsResolver turns a target address into an IP. *tsResolver implements it.
type statsResolver interface {
	resolve(context.Context, string) (netip.Addr, error)
}

// statsFail is why one source has no figures. detail is set for http_status.
type statsFail struct {
	reason string
	detail string
}

// statsTargetView is one target in the stats snapshot. A nil part is omitted.
// Host and Tailscale point at maps the reader does not mutate again.
type statsTargetView struct {
	At        time.Time       `json:"at"`
	Node      *nodeFigures    `json:"node,omitempty"`
	Host      *map[string]any `json:"host,omitempty"`
	Tailscale *map[string]any `json:"tailscale,omitempty"`
}

// sourceTrack is the last scrape and the last failure reason of one source.
// An empty fail means the last read worked, or the source has not failed.
type sourceTrack struct {
	prev *scrape
	fail string
}

type resolvedAddr struct {
	ip netip.Addr
	ok bool
}

// statsReader reads configured exporters on its own loop. It holds no prober,
// alerter or notifier, so a reading cannot change an alert.
type statsReader struct {
	log      *slog.Logger
	env      netEnv
	resolver statsResolver
	clock    tstime.Clock
	targets  func() []Target
	status   func(context.Context) (*ipnstate.Status, error)
	client   *http.Client
	timeout  time.Duration
	maxBody  int64
	sem      chan struct{}
	// record receives each target's view at the end of a round.
	record func(name string, view statsTargetView)

	mu      sync.Mutex
	views   map[string]statsTargetView
	tracks  map[string]sourceTrack
	once    sync.Once
	started chan struct{}
}

func newStatsReader(
	log *slog.Logger,
	env netEnv,
	resolver statsResolver,
	clock tstime.Clock,
	targets func() []Target,
	status func(context.Context) (*ipnstate.Status, error),
) *statsReader {
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	if clock == nil {
		clock = tstime.StdClock{}
	}
	var client *http.Client
	if env != nil {
		client = newStatsClient(env)
	}
	return &statsReader{
		log:      log,
		env:      env,
		resolver: resolver,
		clock:    clock,
		targets:  targets,
		status:   status,
		client:   client,
		timeout:  statsReadTimeout,
		maxBody:  statsMaxBody,
		sem:      make(chan struct{}, statsConcurrency),
		record:   func(string, statsTargetView) {},

		mu:      sync.Mutex{},
		views:   map[string]statsTargetView{},
		tracks:  map[string]sourceTrack{},
		once:    sync.Once{},
		started: nil,
	}
}

// newStatsClient dials through env, ignores proxy variables, and does not
// follow redirects. The read deadline is the request context, not Client.Timeout.
// [http.Transport] detaches a dial from its request, so the dial is bounded too.
func newStatsClient(env netEnv) *http.Client {
	transport := &http.Transport{
		Proxy: nil, // Ignore HTTP_PROXY and reach the exporter directly.
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			dctx, cancel := context.WithTimeout(ctx, statsReadTimeout)
			defer cancel()
			return env.Dial(dctx, network, addr)
		},
		DisableKeepAlives: true,
		ForceAttemptHTTP2: false,
	}
	return &http.Client{
		Transport: transport,
		Timeout:   0,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// run reads every source immediately and then on each tick. The ticker is
// armed before the first round so a slow round cannot skip a tick. started,
// when set by a test, closes after that first round.
func (r *statsReader) run(ctx context.Context) {
	if r == nil || ctx == nil {
		return
	}
	ticker, tick := r.clock.NewTicker(statsInterval)
	defer ticker.Stop()
	r.round(ctx)
	r.markStarted()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick:
			if ctx.Err() != nil {
				return
			}
			r.round(ctx)
		}
	}
}

func (r *statsReader) markStarted() {
	if r.started == nil {
		return
	}
	r.once.Do(func() { close(r.started) })
}

// snapshot is the latest view of every target read so far. It is never nil.
func (r *statsReader) snapshot() map[string]statsTargetView {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make(map[string]statsTargetView, len(r.views))
	maps.Copy(out, r.views)
	return out
}

func (r *statsReader) current() []Target {
	if r.targets == nil {
		return nil
	}
	listed := r.targets()
	out := make([]Target, 0, len(listed))
	for i := range listed {
		if len(listed[i].Stats) == 0 {
			continue
		}
		out = append(out, copyTarget(&listed[i]))
	}
	return out
}

// round reads every configured source, then attaches node figures. Exporter
// reads publish as they finish; a slow Status does not hold them.
func (r *statsReader) round(ctx context.Context) {
	if r == nil || ctx.Err() != nil {
		return
	}
	targets := r.current()
	r.prune(targets)
	if len(targets) == 0 {
		return
	}
	at := r.clock.Now()
	wait, take := r.beginStatus(ctx)
	resolved := make([]resolvedAddr, len(targets))
	var wg sync.WaitGroup
	for i := range targets {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			r.readTarget(ctx, &targets[i], at, &resolved[i])
		}(i)
	}
	wg.Wait()
	select {
	case <-ctx.Done():
		return
	case <-wait:
	}
	if ctx.Err() != nil {
		return
	}
	r.attachNodes(targets, resolved, take())
	r.recordRound(targets)
}

func (r *statsReader) recordRound(targets []Target) {
	views := r.snapshot()
	for i := range targets {
		if view, ok := views[targets[i].Name]; ok {
			r.record(targets[i].Name, view)
		}
	}
}

func (r *statsReader) beginStatus(ctx context.Context) (<-chan struct{}, func() *ipnstate.Status) {
	done := make(chan struct{})
	if r.status == nil {
		close(done)
		return done, func() *ipnstate.Status { return nil }
	}
	var (
		mu sync.Mutex
		st *ipnstate.Status
	)
	go func() {
		defer close(done)
		sctx, cancel := context.WithTimeout(ctx, r.timeout)
		defer cancel()
		got, err := r.status(sctx)
		if err != nil {
			return
		}
		mu.Lock()
		st = got
		mu.Unlock()
	}()
	return done, func() *ipnstate.Status {
		mu.Lock()
		defer mu.Unlock()
		return st
	}
}

func (r *statsReader) readTarget(ctx context.Context, t *Target, at time.Time, dest *resolvedAddr) {
	if ctx.Err() != nil {
		return
	}
	var (
		ip        netip.Addr
		resolvErr error
	)
	looked := make(chan struct{})
	go func() {
		defer close(looked)
		ip, resolvErr = r.lookup(ctx, t.Addr)
		if resolvErr == nil && dest != nil {
			dest.ip = ip
			dest.ok = true
		}
	}()
	var wg sync.WaitGroup
	for i := range t.Stats {
		wg.Add(1)
		go func(src statsSource) {
			defer wg.Done()
			if src.Kind == statsNodeExporter {
				r.readNodeExporter(ctx, t, src)
				return
			}
			<-looked
			r.readTailscale(ctx, t, src, ip, resolvErr, at)
		}(t.Stats[i])
	}
	wg.Wait()
	<-looked
}

func (r *statsReader) lookup(ctx context.Context, addr string) (netip.Addr, error) {
	if ip, err := netip.ParseAddr(strings.TrimSpace(addr)); err == nil {
		return ip.Unmap(), nil
	}
	if r.resolver == nil {
		return netip.Addr{}, &net.DNSError{
			UnwrapErr: nil, Err: "unresolved", Name: addr, Server: "",
			IsTimeout: false, IsTemporary: false, IsNotFound: true,
		}
	}
	lctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	ip, err := r.resolver.resolve(lctx, addr)
	if err != nil {
		return netip.Addr{}, err
	}
	return ip.Unmap(), nil
}

func (r *statsReader) readNodeExporter(ctx context.Context, t *Target, src statsSource) {
	r.readMetrics(ctx, t, src, net.JoinHostPort(t.Addr, strconv.Itoa(src.Port)), nodeMetricPrefix)
}

func (r *statsReader) readTailscale(
	ctx context.Context, t *Target, src statsSource, ip netip.Addr, resolvErr error, at time.Time,
) {
	if resolvErr != nil {
		if ctx.Err() != nil {
			return
		}
		r.failSource(ctx, t, src, &statsFail{reason: statsDialReason(resolvErr), detail: ""}, at)
		return
	}
	if !ip.IsValid() || !tsaddr.IsTailscaleIP(ip) {
		r.failSource(ctx, t, src, &statsFail{reason: statsReasonNotTailscale, detail: ""}, at)
		return
	}
	hostport := net.JoinHostPort(ip.String(), strconv.Itoa(src.Port))
	r.readMetrics(ctx, t, src, hostport, tsMetricPrefix)
}

// readMetrics stamps the reading after it has a slot, not when the round began,
// so a rate is divided by the time that really passed between two readings.
func (r *statsReader) readMetrics(ctx context.Context, t *Target, src statsSource, hostport, prefix string) {
	if err := r.acquire(ctx); err != nil {
		return
	}
	defer r.release()
	at := r.clock.Now()
	body, fail := r.getBody(ctx, hostport)
	if fail == nil && body == nil {
		return
	}
	if fail != nil {
		r.failSource(ctx, t, src, fail, at)
		return
	}
	cur, err := parseExposition(bytes.NewReader(body), at)
	if err != nil || !scrapeHasPrefix(cur, prefix) {
		r.failSource(ctx, t, src, &statsFail{reason: statsReasonNotMetrics, detail: ""}, at)
		return
	}
	prev := r.noteSuccess(ctx, t.Name, src, &cur)
	part := deriveHost(prev, cur)
	if src.Kind == statsTailscale {
		part = deriveTailscale(prev, cur)
	}
	dropNonFinite(part)
	r.storePart(t.Name, at, src.Kind, &part)
}

func (r *statsReader) acquire(ctx context.Context) error {
	select {
	case r.sem <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (r *statsReader) release() { <-r.sem }

func (r *statsReader) getBody(ctx context.Context, hostport string) ([]byte, *statsFail) {
	if r.client == nil {
		return nil, &statsFail{reason: statsReasonUnreachable, detail: ""}
	}
	readCtx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(readCtx, http.MethodGet, metricsURL(hostport), nil)
	if err != nil {
		return nil, &statsFail{reason: statsReasonUnreachable, detail: ""}
	}
	resp, err := r.client.Do(req)
	if err != nil {
		return nil, dialFail(ctx, err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, &statsFail{
			reason: statsReasonHTTPStatus,
			detail: fmt.Sprintf("HTTP %d", resp.StatusCode),
		}
	}
	return r.readBody(ctx, resp)
}

func metricsURL(hostport string) string {
	return "http://" + hostport + metricsPath
}

func dialFail(ctx context.Context, err error) *statsFail {
	if ctx.Err() != nil {
		return nil
	}
	return &statsFail{reason: statsDialReason(err), detail: ""}
}

func (r *statsReader) readBody(ctx context.Context, resp *http.Response) ([]byte, *statsFail) {
	if resp.ContentLength > r.maxBody {
		return nil, &statsFail{reason: statsReasonTooLarge, detail: ""}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, r.maxBody+1))
	if err != nil {
		return nil, dialFail(ctx, err)
	}
	if int64(len(body)) > r.maxBody {
		return nil, &statsFail{reason: statsReasonTooLarge, detail: ""}
	}
	if costlyExposition(body) {
		return nil, &statsFail{reason: statsReasonTooLarge, detail: ""}
	}
	return body, nil
}

// costlyExposition reports a body that is small enough to read but not to
// parse. The parser's work grows with the square of the labels on a line and it
// cannot be cancelled, so one target could otherwise hold the collector's CPU.
// Counting "=" may count one inside a label value, which only overstates it.
func costlyExposition(body []byte) bool {
	lines := 0
	for line := range bytes.Lines(body) {
		lines++
		if lines > statsMaxLines {
			return true
		}
		if bytes.HasPrefix(bytes.TrimLeft(line, " \t"), []byte("#")) {
			continue
		}
		if bytes.Count(line, []byte("=")) > statsMaxLabels {
			return true
		}
	}
	return false
}

// statsDialReason maps a dial or read error onto a failure reason.
// A dropped tailnet policy never answers, so it arrives as a timeout.
func statsDialReason(err error) string {
	if err == nil {
		return statsReasonUnreachable
	}
	if errors.Is(err, context.DeadlineExceeded) || netTimeout(err) {
		return statsReasonTimeout
	}
	if errors.Is(err, syscall.ECONNREFUSED) {
		return statsReasonRefused
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return statsReasonUnresolved
	}
	return statsReasonUnreachable
}

func scrapeHasPrefix(s scrape, prefix string) bool {
	for name := range s.families {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func (r *statsReader) failSource(
	ctx context.Context, t *Target, src statsSource, fail *statsFail, at time.Time,
) {
	r.noteFail(ctx, t.Name, src, fail)
	r.storePart(t.Name, at, src.Kind, failurePtr(fail))
}

func failurePtr(fail *statsFail) *map[string]any {
	// dropReasonError is the word "error", which is also the JSON field name.
	out := map[string]any{dropReasonError: fail.reason}
	if fail.detail != "" {
		out["detail"] = fail.detail
	}
	return &out
}

func (r *statsReader) noteFail(ctx context.Context, name string, src statsSource, fail *statsFail) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := trackKey(name, src)
	tr := r.tracks[key]
	tr.prev = nil
	if tr.fail != fail.reason {
		r.log.WarnContext(ctx, logStatsDown, "target", name, "source", src.String(), "reason", fail.reason)
		tr.fail = fail.reason
	}
	r.tracks[key] = tr
}

func (r *statsReader) noteSuccess(ctx context.Context, name string, src statsSource, cur *scrape) *scrape {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := trackKey(name, src)
	tr := r.tracks[key]
	prev := tr.prev
	if tr.fail != "" {
		r.log.InfoContext(ctx, logStatsRecovered, "target", name, "source", src.String())
		tr.fail = ""
	}
	tr.prev = cur
	r.tracks[key] = tr
	return prev
}

func trackKey(name string, src statsSource) string {
	return name + "\x00" + string(src.Kind)
}

func (r *statsReader) storePart(name string, at time.Time, kind statsKind, part *map[string]any) {
	if part == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	view := r.views[name]
	view.At = at
	switch kind {
	case statsNodeExporter:
		view.Host = part
	case statsTailscale:
		view.Tailscale = part
	default:
		return
	}
	r.views[name] = view
}

func (r *statsReader) attachNodes(targets []Target, resolved []resolvedAddr, st *ipnstate.Status) {
	for i := range targets {
		var node *nodeFigures
		if i < len(resolved) && resolved[i].ok {
			if n, ok := nodeViewFrom(peerWithIP(st, resolved[i].ip)); ok {
				node = &n
			}
		}
		r.setNode(targets[i].Name, node)
	}
}

func (r *statsReader) setNode(name string, node *nodeFigures) {
	r.mu.Lock()
	defer r.mu.Unlock()
	view, found := r.views[name]
	if !found {
		return
	}
	view.Node = node
	r.views[name] = view
}

func (r *statsReader) prune(targets []Target) {
	keep := make(map[string]bool, len(targets))
	for _, t := range targets {
		keep[t.Name] = true
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for name := range r.views {
		if !keep[name] {
			delete(r.views, name)
		}
	}
	for key := range r.tracks {
		name, _, _ := strings.Cut(key, "\x00")
		if !keep[name] {
			delete(r.tracks, key)
		}
	}
}
