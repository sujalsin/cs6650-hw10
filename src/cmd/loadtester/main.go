package main

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

type loadConfig struct {
	LeaderURL      string        `json:"leader_url"`
	ReadTargets    []string      `json:"read_targets"`
	ReadRatio      float64       `json:"read_ratio"`
	Duration       time.Duration `json:"duration"`
	Concurrency    int           `json:"concurrency"`
	KeyCount       int           `json:"key_count"`
	ThinkTime      time.Duration `json:"think_time"`
	RequestTimeout time.Duration `json:"request_timeout"`
	OutputPath     string        `json:"-"`
}

type metricRecord struct {
	Timestamp                time.Time `json:"timestamp"`
	Operation                string    `json:"operation"`
	Target                   string    `json:"target"`
	Key                      string    `json:"key"`
	LatencyMillis            float64   `json:"latency_ms"`
	Status                   string    `json:"status"`
	Version                  *int64    `json:"version,omitempty"`
	ExpectedVersion          *int64    `json:"expected_version,omitempty"`
	IntervalSinceWriteMillis *float64  `json:"interval_since_write_ms,omitempty"`
	Error                    string    `json:"error,omitempty"`
}

type summaryStats struct {
	TotalReads      int                       `json:"total_reads"`
	TotalWrites     int                       `json:"total_writes"`
	ReadErrors      int                       `json:"read_errors"`
	WriteErrors     int                       `json:"write_errors"`
	StaleReads      int                       `json:"stale_reads"`
	MissReads       int                       `json:"miss_reads"`
	DurationMillis  float64                   `json:"duration_ms"`
	AvgReadLatency  float64                   `json:"avg_read_latency_ms"`
	AvgWriteLatency float64                   `json:"avg_write_latency_ms"`
	ReadLatencyP50  float64                   `json:"read_latency_p50_ms"`
	ReadLatencyP90  float64                   `json:"read_latency_p90_ms"`
	ReadLatencyP99  float64                   `json:"read_latency_p99_ms"`
	WriteLatencyP50 float64                   `json:"write_latency_p50_ms"`
	WriteLatencyP90 float64                   `json:"write_latency_p90_ms"`
	WriteLatencyP99 float64                   `json:"write_latency_p99_ms"`
	IntervalP50     float64                   `json:"interval_p50_ms"`
	IntervalP90     float64                   `json:"interval_p90_ms"`
	IntervalP99     float64                   `json:"interval_p99_ms"`
	PerTarget       map[string]*targetSummary `json:"per_target"`
	readLatencySum  float64
	writeLatencySum float64
	readLatencies   []float64
	writeLatencies  []float64
	intervals       []float64
}

type targetSummary struct {
	Reads       int `json:"reads"`
	ReadErrors  int `json:"read_errors"`
	StaleReads  int `json:"stale_reads"`
	Writes      int `json:"writes"`
	WriteErrors int `json:"write_errors"`
}

type metricsOutput struct {
	GeneratedAt time.Time      `json:"generated_at"`
	Config      loadConfig     `json:"config"`
	Summary     summaryStats   `json:"summary"`
	Records     []metricRecord `json:"records"`
}

func main() {
	cfg := parseFlags()
	if err := runLoadTest(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "load tester error: %v\n", err)
		os.Exit(1)
	}
}

// parseFlags reads CLI options and builds the configuration that drives one load run.
func parseFlags() loadConfig {
	var cfg loadConfig
	var readTargetsRaw string

	flag.StringVar(&cfg.LeaderURL, "leader", "", "Base URL of the leader node (writes target)")
	flag.StringVar(&readTargetsRaw, "read-targets", "", "Comma-separated list of read target base URLs")
	flag.Float64Var(&cfg.ReadRatio, "read-ratio", 0.5, "Fraction of operations that are reads (0.0 - 1.0)")
	flag.DurationVar(&cfg.Duration, "duration", 30*time.Second, "Total duration of the load test")
	flag.IntVar(&cfg.Concurrency, "concurrency", 8, "Number of concurrent worker goroutines")
	flag.IntVar(&cfg.KeyCount, "key-count", 32, "Number of logical keys to cycle through (smaller => more locality)")
	flag.DurationVar(&cfg.ThinkTime, "think", 0, "Optional sleep between operations for each worker")
	flag.DurationVar(&cfg.RequestTimeout, "timeout", 4*time.Second, "Timeout per HTTP request")
	flag.StringVar(&cfg.OutputPath, "out", "metrics.json", "Path to write metrics JSON output")
	flag.Parse()

	if cfg.LeaderURL == "" {
		exitUsage("leader URL is required")
	}

	cfg.LeaderURL = sanitizeBaseURL(cfg.LeaderURL)

	cfg.ReadTargets = parseTargetList(readTargetsRaw)
	if len(cfg.ReadTargets) == 0 {
		cfg.ReadTargets = []string{cfg.LeaderURL}
	}
	for i := range cfg.ReadTargets {
		cfg.ReadTargets[i] = sanitizeBaseURL(cfg.ReadTargets[i])
	}

	if cfg.ReadRatio < 0 || cfg.ReadRatio > 1 {
		exitUsage("read-ratio must be between 0.0 and 1.0")
	}
	if cfg.Duration <= 0 {
		exitUsage("duration must be positive")
	}
	if cfg.Concurrency <= 0 {
		exitUsage("concurrency must be positive")
	}
	if cfg.KeyCount <= 0 {
		exitUsage("key-count must be positive")
	}
	if cfg.RequestTimeout <= 0 {
		exitUsage("timeout must be positive")
	}

	return cfg
}

// runLoadTest coordinates workers and the metrics collector, then writes the results.
func runLoadTest(cfg loadConfig) error {
	fmt.Printf("Starting load test\n  leader: %s\n  read targets: %s\n  duration: %s\n  concurrency: %d\n  read ratio: %.2f\n  keys: %d\n  output: %s\n\n",
		cfg.LeaderURL, strings.Join(cfg.ReadTargets, ", "), cfg.Duration, cfg.Concurrency, cfg.ReadRatio, cfg.KeyCount, cfg.OutputPath)

	ctx, cancel := context.WithTimeout(context.Background(), cfg.Duration)
	defer cancel()

	state := newKeyState()
	client := &http.Client{Timeout: cfg.RequestTimeout}

	metricsCh := make(chan metricRecord, cfg.Concurrency*4)
	collector := newMetricsCollector(cfg)
	var collectorWG sync.WaitGroup
	collectorWG.Add(1)
	go func() {
		defer collectorWG.Done()
		collector.run(metricsCh)
	}()

	var workers sync.WaitGroup
	for i := 0; i < cfg.Concurrency; i++ {
		workers.Add(1)
		go func(workerID int) {
			defer workers.Done()
			worker(ctx, workerID, cfg, state, client, metricsCh)
		}(i)
	}

	workers.Wait()
	close(metricsCh)
	collectorWG.Wait()

	output := metricsOutput{
		GeneratedAt: time.Now().UTC(),
		Config:      cfg,
		Summary:     collector.summary,
		Records:     collector.records,
	}

	if err := writeOutput(cfg.OutputPath, output); err != nil {
		return fmt.Errorf("write output: %w", err)
	}

	printSummary(output.Summary, cfg.OutputPath)
	return nil
}

// worker issues read or write operations until the context deadline is hit.
func worker(ctx context.Context, id int, cfg loadConfig, state *keyState, client *http.Client, metrics chan<- metricRecord) {
	rng := rand.New(rand.NewSource(time.Now().UnixNano() + int64(id)*7919))
	readThreshold := cfg.ReadRatio

	for {
		select {
		case <-ctx.Done():
			return
		default:
		}

		key := fmt.Sprintf("key-%d", rng.Intn(cfg.KeyCount))

		if rng.Float64() < readThreshold {
			target := cfg.ReadTargets[rng.Intn(len(cfg.ReadTargets))]
			rec := performRead(ctx, client, cfg, state, key, target)
			metrics <- rec
		} else {
			rec := performWrite(ctx, client, cfg, state, key, randomValue(rng))
			metrics <- rec
		}

		if cfg.ThinkTime > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(cfg.ThinkTime):
			}
		}
	}
}

// performWrite sends a single POST /set and records response details.
func performWrite(ctx context.Context, client *http.Client, cfg loadConfig, state *keyState, key, value string) metricRecord {
	start := time.Now()
	versionPtr := (*int64)(nil)

	rec := metricRecord{
		Timestamp:     start,
		Operation:     "write",
		Target:        cfg.LeaderURL,
		Key:           key,
		Status:        "ok",
		LatencyMillis: 0,
	}

	payload := map[string]string{"key": key, "value": value}
	body, _ := json.Marshal(payload)

	reqCtx, cancel := context.WithTimeout(ctx, cfg.RequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, cfg.LeaderURL+"/set", bytes.NewReader(body))
	if err != nil {
		rec.Status = "error"
		rec.Error = err.Error()
		return rec
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		rec.Status = "error"
		rec.Error = err.Error()
		rec.LatencyMillis = toMillis(time.Since(start))
		return rec
	}
	defer resp.Body.Close()

	rec.LatencyMillis = toMillis(time.Since(start))

	if resp.StatusCode != http.StatusCreated {
		rec.Status = "error"
		bodyBytes, _ := io.ReadAll(resp.Body)
		rec.Error = fmt.Sprintf("unexpected status %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
		return rec
	}

	var sr setResponse
	if err := json.NewDecoder(resp.Body).Decode(&sr); err != nil {
		rec.Status = "error"
		rec.Error = fmt.Sprintf("decode response: %v", err)
		return rec
	}

	versionPtr = ptrInt64(sr.Version)
	rec.Version = versionPtr
	state.UpdateWrite(key, sr.Version, start)
	return rec
}

// performRead runs a GET /get against one target and labels stale or missing data.
func performRead(ctx context.Context, client *http.Client, cfg loadConfig, state *keyState, key, target string) metricRecord {
	start := time.Now()
	rec := metricRecord{
		Timestamp:     start,
		Operation:     "read",
		Target:        target,
		Key:           key,
		Status:        "ok",
		LatencyMillis: 0,
	}

	reqCtx, cancel := context.WithTimeout(ctx, cfg.RequestTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(reqCtx, http.MethodGet, target+"/get?key="+url.QueryEscape(key), nil)
	if err != nil {
		rec.Status = "error"
		rec.Error = err.Error()
		return rec
	}

	resp, err := client.Do(req)
	if err != nil {
		rec.Status = "error"
		rec.Error = err.Error()
		rec.LatencyMillis = toMillis(time.Since(start))
		return rec
	}
	defer resp.Body.Close()

	rec.LatencyMillis = toMillis(time.Since(start))

	expectedVersion, hasExpected := state.ExpectedVersion(key)
	if hasExpected {
		rec.ExpectedVersion = ptrInt64(expectedVersion)
	}

	if interval, ok := state.IntervalSinceWrite(key, start); ok {
		ms := toMillis(interval)
		rec.IntervalSinceWriteMillis = &ms
	}

	switch resp.StatusCode {
	case http.StatusOK:
		var vr valueResponse
		if err := json.NewDecoder(resp.Body).Decode(&vr); err != nil {
			rec.Status = "error"
			rec.Error = fmt.Sprintf("decode response: %v", err)
			return rec
		}
		rec.Version = ptrInt64(vr.Version)

		if hasExpected && vr.Version < expectedVersion {
			rec.Status = "stale"
		} else {
			state.ObserveRead(key, vr.Version)
		}
	case http.StatusNotFound:
		rec.Status = "miss"
	default:
		bodyBytes, _ := io.ReadAll(resp.Body)
		rec.Status = "error"
		rec.Error = fmt.Sprintf("status %d: %s", resp.StatusCode, strings.TrimSpace(string(bodyBytes)))
	}

	return rec
}

func randomValue(rng *rand.Rand) string {
	return fmt.Sprintf("v-%d-%d", time.Now().UnixNano(), rng.Int63())
}

func sanitizeBaseURL(raw string) string {
	trimmed := strings.TrimSpace(raw)
	trimmed = strings.TrimRight(trimmed, "/")
	if !strings.HasPrefix(trimmed, "http://") && !strings.HasPrefix(trimmed, "https://") {
		trimmed = "http://" + trimmed
	}
	return trimmed
}

func parseTargetList(raw string) []string {
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part != "" {
			result = append(result, part)
		}
	}
	return result
}

func exitUsage(msg string) {
	fmt.Fprintf(os.Stderr, "loadtester: %s\n\n", msg)
	flag.Usage()
	os.Exit(2)
}

func writeOutput(path string, output metricsOutput) error {
	data, err := json.MarshalIndent(output, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0o644)
}

func printSummary(summary summaryStats, outputPath string) {
	fmt.Printf("Load test finished in %.2fs\n", summary.DurationMillis/1000)
	fmt.Printf("  Reads:  %d (stale: %d, errors: %d, miss: %d)\n", summary.TotalReads, summary.StaleReads, summary.ReadErrors, summary.MissReads)
	fmt.Printf("  Writes: %d (errors: %d)\n", summary.TotalWrites, summary.WriteErrors)
	fmt.Printf("  Avg latencies -> read: %.2f ms, write: %.2f ms\n", summary.AvgReadLatency, summary.AvgWriteLatency)
	if summary.TotalReads > 0 {
		fmt.Printf("  Read latency p50/p90/p99: %.2f / %.2f / %.2f ms\n", summary.ReadLatencyP50, summary.ReadLatencyP90, summary.ReadLatencyP99)
	}
	if summary.TotalWrites > 0 {
		fmt.Printf("  Write latency p50/p90/p99: %.2f / %.2f / %.2f ms\n", summary.WriteLatencyP50, summary.WriteLatencyP90, summary.WriteLatencyP99)
	}
	if len(summary.intervals) > 0 {
		fmt.Printf("  Read-after-write interval p50/p90/p99: %.2f / %.2f / %.2f ms\n", summary.IntervalP50, summary.IntervalP90, summary.IntervalP99)
	}
	fmt.Printf("  Metrics written to %s\n", outputPath)
}

type metricsCollector struct {
	cfg     loadConfig
	start   time.Time
	end     time.Time
	summary summaryStats
	records []metricRecord
}

func newMetricsCollector(cfg loadConfig) *metricsCollector {
	return &metricsCollector{
		cfg: cfg,
		summary: summaryStats{
			PerTarget: make(map[string]*targetSummary),
		},
	}
}

// run drives the collection loop, aggregates metrics, and computes summary statistics.
func (mc *metricsCollector) run(ch <-chan metricRecord) {
	mc.start = time.Now()
	for rec := range ch {
		mc.records = append(mc.records, rec)
		mc.consume(rec)
	}
	mc.end = time.Now()
	duration := mc.end.Sub(mc.start)
	mc.summary.DurationMillis = toMillis(duration)

	if mc.summary.TotalReads > 0 {
		mc.summary.AvgReadLatency = mc.summary.readLatencySum / float64(mc.summary.TotalReads)
		if stats := percentileTriple(mc.summary.readLatencies); stats != nil {
			mc.summary.ReadLatencyP50 = stats.p50
			mc.summary.ReadLatencyP90 = stats.p90
			mc.summary.ReadLatencyP99 = stats.p99
		}
	}
	if mc.summary.TotalWrites > 0 {
		mc.summary.AvgWriteLatency = mc.summary.writeLatencySum / float64(mc.summary.TotalWrites)
		if stats := percentileTriple(mc.summary.writeLatencies); stats != nil {
			mc.summary.WriteLatencyP50 = stats.p50
			mc.summary.WriteLatencyP90 = stats.p90
			mc.summary.WriteLatencyP99 = stats.p99
		}
	}
	if len(mc.summary.intervals) > 0 {
		if stats := percentileTriple(mc.summary.intervals); stats != nil {
			mc.summary.IntervalP50 = stats.p50
			mc.summary.IntervalP90 = stats.p90
			mc.summary.IntervalP99 = stats.p99
		}
	}
}

// consume updates counters and per-target stats for each metric record.
func (mc *metricsCollector) consume(rec metricRecord) {
	switch rec.Operation {
	case "read":
		mc.summary.TotalReads++
		mc.summary.readLatencySum += rec.LatencyMillis
		if rec.Status != "error" {
			mc.summary.readLatencies = append(mc.summary.readLatencies, rec.LatencyMillis)
			if rec.IntervalSinceWriteMillis != nil {
				mc.summary.intervals = append(mc.summary.intervals, *rec.IntervalSinceWriteMillis)
			}
		}
		target := mc.targetSummary(rec.Target)
		target.Reads++

		switch rec.Status {
		case "error":
			mc.summary.ReadErrors++
			target.ReadErrors++
		case "stale":
			mc.summary.StaleReads++
			target.StaleReads++
		case "miss":
			mc.summary.MissReads++
		}
	case "write":
		mc.summary.TotalWrites++
		mc.summary.writeLatencySum += rec.LatencyMillis
		if rec.Status != "error" {
			mc.summary.writeLatencies = append(mc.summary.writeLatencies, rec.LatencyMillis)
		}
		target := mc.targetSummary(rec.Target)
		target.Writes++

		if rec.Status == "error" {
			mc.summary.WriteErrors++
			target.WriteErrors++
		}
	}
}

// targetSummary lazily initializes per-target counters.
func (mc *metricsCollector) targetSummary(target string) *targetSummary {
	if ts, ok := mc.summary.PerTarget[target]; ok {
		return ts
	}
	ts := &targetSummary{}
	mc.summary.PerTarget[target] = ts
	return ts
}

type keyState struct {
	mu        sync.RWMutex
	versions  map[string]int64
	lastWrite map[string]time.Time
}

func newKeyState() *keyState {
	return &keyState{
		versions:  make(map[string]int64),
		lastWrite: make(map[string]time.Time),
	}
}

func (ks *keyState) UpdateWrite(key string, version int64, ts time.Time) {
	ks.mu.Lock()
	ks.versions[key] = version
	ks.lastWrite[key] = ts
	ks.mu.Unlock()
}

func (ks *keyState) ExpectedVersion(key string) (int64, bool) {
	ks.mu.RLock()
	defer ks.mu.RUnlock()
	version, ok := ks.versions[key]
	return version, ok
}

func (ks *keyState) ObserveRead(key string, version int64) {
	ks.mu.Lock()
	if current, ok := ks.versions[key]; !ok || version > current {
		ks.versions[key] = version
	}
	ks.mu.Unlock()
}

func (ks *keyState) IntervalSinceWrite(key string, at time.Time) (time.Duration, bool) {
	ks.mu.RLock()
	ts, ok := ks.lastWrite[key]
	ks.mu.RUnlock()
	if !ok {
		return 0, false
	}
	return at.Sub(ts), true
}

type setResponse struct {
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

type valueResponse struct {
	Value   string    `json:"value"`
	Version int64     `json:"version"`
	Updated time.Time `json:"updated"`
}

func ptrInt64(v int64) *int64 {
	value := v
	return &value
}

func toMillis(d time.Duration) float64 {
	return float64(d) / float64(time.Millisecond)
}

type percentileSnapshot struct {
	p50 float64
	p90 float64
	p99 float64
}

// percentileTriple precomputes p50/p90/p99 for a slice used in the summary output.
func percentileTriple(values []float64) *percentileSnapshot {
	if len(values) == 0 {
		return nil
	}
	sorted := append([]float64(nil), values...)
	sort.Float64s(sorted)
	return &percentileSnapshot{
		p50: percentile(sorted, 0.50),
		p90: percentile(sorted, 0.90),
		p99: percentile(sorted, 0.99),
	}
}

func percentile(sorted []float64, fraction float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	if fraction <= 0 {
		return sorted[0]
	}
	if fraction >= 1 {
		return sorted[len(sorted)-1]
	}
	index := fraction * float64(len(sorted)-1)
	lower := int(index)
	upper := lower + 1
	if upper >= len(sorted) {
		return sorted[lower]
	}
	weight := index - float64(lower)
	return sorted[lower]*(1-weight) + sorted[upper]*weight
}
