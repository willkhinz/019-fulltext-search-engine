package bench

import (
	"fmt"
	"math/rand"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"fts/internal/index"
	"fts/internal/search"
)

type StressConfig struct {
	Duration         time.Duration
	Writers          int
	Readers          int
	Preload          int
	FreshnessSamples int
	QueryMixSize     int
	Seed             int64
}

func DefaultStressConfig() StressConfig {
	return StressConfig{
		Duration:         30 * time.Second,
		Writers:          4,
		Readers:          4,
		Preload:          50_000,
		FreshnessSamples: 40,
		QueryMixSize:     200,
		Seed:             7,
	}
}

type DriftRow struct {
	Term     string `json:"term"`
	GroundDF int    `json:"ground_df"`
	EngineDF uint64 `json:"engine_df"`
	AbsErr   int64  `json:"abs_err"`
}

type StressReport struct {
	Config               StressConfig
	Inserts              uint64
	Deletes              uint64
	LedgerFinal          int
	QueriesRun           uint64
	QPS                  float64
	QueryLatencyUS       *Latencies
	FreshnessUS          *Latencies
	Errors               []string
	MaxSegmentsObsv      int
	Stats                index.CorpusStats
	DriftRows            []DriftRow
	DriftMaxAbsErrDF     int64
	DriftToleranceDF     int64
	NExact               bool
	SumLenExact          bool
	DriftExactAfterPurge []DriftRow
	PurgedExactOK        bool
	Elapsed              time.Duration
}

type ledgerEntry struct {
	bodyTerms map[string]struct{}
	titleLen  int
	bodyLen   int
}

func RunStress(cfg StressConfig) (*StressReport, error) {
	start := time.Now()
	schema := makeBenchSchema()
	opts := index.DefaultOptions()
	opts.SealPeriod = 150 * time.Millisecond
	opts.SealThresholdDocs = 20000
	opts.MergeTrigger = 6
	opts.MergeMaxFanIn = 5
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()

	gen := NewGenerator(cfg.Seed, 96, 12)
	bodyF := mustField(schema, "body")
	analyzer := schema.Fields[bodyF].Analyzer

	var mu sync.RWMutex
	ledger := make(map[string]*ledgerEntry, cfg.Preload+1024)
	dfGround := make(map[string]int)
	sumLenGround := int64(0)
	liveCounter := atomic.Int64{}
	for i := 0; i < cfg.Preload; i++ {
		id := fmt.Sprintf("pre-%08d", i)
		d := gen.Doc(i)
		idoc := gen.ToIndexDoc(d)
		ix.Insert(idoc)
		toks := analyzer.Analyze(d.Body)
		le := &ledgerEntry{bodyTerms: map[string]struct{}{}, titleLen: len(analyzer.Analyze(d.Title)), bodyLen: len(toks)}
		for _, tk := range toks {
			le.bodyTerms[tk.Term] = struct{}{}
		}
		ledger[id] = le
		for t := range le.bodyTerms {
			dfGround[t]++
		}
		sumLenGround += int64(le.bodyLen)
	}
	liveCounter.Store(int64(cfg.Preload))

	waitSearchable(ix, cfg.Preload)

	rep := &StressReport{Config: cfg, QueryLatencyUS: &Latencies{}, FreshnessUS: &Latencies{}}
	var errMu sync.Mutex
	addErr := func(format string, args ...interface{}) {
		errMu.Lock()
		defer errMu.Unlock()
		if len(rep.Errors) < 20 {
			rep.Errors = append(rep.Errors, fmt.Sprintf(format, args...))
		}
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	var inserts, deletes, queries uint64
	maxSegs := int32(ix.SegmentCount())

	queryCases := gen.ScaleQueryMix(cfg.QueryMixSize)

	for w := 0; w < cfg.Writers; w++ {
		wg.Add(1)
		go func(wid int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(cfg.Seed + int64(wid)*1000))
			docID := cfg.Preload + wid*10_000_000
			for {
				select {
				case <-stop:
					return
				default:
				}
				u := rng.Float64()
				switch {
				case u < 0.60:
					docID++
					id := fmt.Sprintf("live-%d-%08d", wid, docID)
					d := gen.ToIndexDoc(gen.Doc(int(docID)))
					ix.Insert(d)
					toks := analyzer.Analyze(d.Fields["body"])
					le := &ledgerEntry{bodyTerms: map[string]struct{}{}, bodyLen: len(toks), titleLen: len(analyzer.Analyze(d.Fields["title"]))}
					for _, tk := range toks {
						le.bodyTerms[tk.Term] = struct{}{}
					}
					mu.Lock()
					ledger[id] = le
					for t := range le.bodyTerms {
						dfGround[t]++
					}
					sumLenGround += int64(le.bodyLen)
					mu.Unlock()
					liveCounter.Add(1)
					atomic.AddUint64(&inserts, 1)
				case u < 0.85:
					mu.RLock()
					n := len(ledger)
					if n == 0 {
						mu.RUnlock()
						continue
					}
					idxPick := rng.Intn(n)
					var victim string
					i := 0
					for k := range ledger {
						if i == idxPick {
							victim = k
							break
						}
						i++
					}
					mu.RUnlock()
					if victim == "" {
						continue
					}
					ix.Delete(victim)
					mu.Lock()
					if le, ok := ledger[victim]; ok {
						for t := range le.bodyTerms {
							dfGround[t]--
							if dfGround[t] <= 0 {
								delete(dfGround, t)
							}
						}
						sumLenGround -= int64(le.bodyLen)
						delete(ledger, victim)
						mu.Unlock()
						liveCounter.Add(-1)
						atomic.AddUint64(&deletes, 1)
					} else {
						mu.Unlock()
					}
				default:
					mu.RLock()
					n := len(ledger)
					if n == 0 {
						mu.RUnlock()
						continue
					}
					idxPick := rng.Intn(n)
					var victim string
					i := 0
					for k := range ledger {
						if i == idxPick {
							victim = k
							break
						}
						i++
					}
					mu.RUnlock()
					if victim == "" {
						continue
					}
					d := gen.ToIndexDoc(gen.Doc(int(docID)))
					docID++
					ix.Update(victim, d)
					toks := analyzer.Analyze(d.Fields["body"])
					le := &ledgerEntry{bodyTerms: map[string]struct{}{}, bodyLen: len(toks), titleLen: len(analyzer.Analyze(d.Fields["title"]))}
					for _, tk := range toks {
						le.bodyTerms[tk.Term] = struct{}{}
					}
					mu.Lock()
					if old, ok := ledger[victim]; ok {
						for t := range old.bodyTerms {
							dfGround[t]--
							if dfGround[t] <= 0 {
								delete(dfGround, t)
							}
						}
						sumLenGround -= int64(old.bodyLen)
					} else {
						liveCounter.Add(1)
					}
					ledger[victim] = le
					for t := range le.bodyTerms {
						dfGround[t]++
					}
					sumLenGround += int64(le.bodyLen)
					mu.Unlock()
					atomic.AddUint64(&inserts, 1)
				}
			}
		}(w)
	}

	for rd := 0; rd < cfg.Readers; rd++ {
		wg.Add(1)
		go func(rd int) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(cfg.Seed + 500 + int64(rd)))
			for {
				select {
				case <-stop:
					return
				default:
				}
				qc := queryCases[rng.Intn(len(queryCases))]
				t0 := time.Now()
				res, err := search.Search(ix, search.SearchRequest{Query: qc.Text, TopK: 10})
				us := time.Since(t0).Microseconds()
				if err != nil {
					addErr("query %q error: %v", qc.Text, err)
					continue
				}
				atomic.AddUint64(&queries, 1)
				rep.QueryLatencyUS.Add(us)
				seen := map[string]bool{}
				for _, h := range res.Hits {
					if seen[h.ExtID] {
						addErr("duplicate hit %s for %q", h.ExtID, qc.Text)
					}
					seen[h.ExtID] = true
					mu.RLock()
					_, alive := ledger[h.ExtID]
					mu.RUnlock()
					if !alive {
						addErr("hit %s not in ledger (query %q)", h.ExtID, qc.Text)
					}
				}
				curSegs := int32(ix.SegmentCount())
				for {
					old := maxSegs
					if curSegs <= old || atomic.CompareAndSwapInt32(&maxSegs, old, curSegs) {
						break
					}
				}
			}
		}(rd)
	}

	freshDone := make(chan struct{})
	go func() {
		defer close(freshDone)
		rng := rand.New(rand.NewSource(cfg.Seed + 999))
		interval := cfg.Duration / time.Duration(maxInt(1, cfg.FreshnessSamples))
		next := time.Now().Add(interval / 2)
		for sample := 0; sample < cfg.FreshnessSamples; sample++ {
			sleep := time.Until(next)
			if sleep > 0 {
				time.Sleep(sleep)
			}
			next = time.Now().Add(interval)
			select {
			case <-stop:
				return
			default:
			}
			nonce := fmt.Sprintf("zznonce%09d", rng.Int63())
			id := fmt.Sprintf("fresh-%d-%d", sample, rng.Int63())
			d := &index.Document{
				ExtID:  id,
				Fields: map[string]string{"title": "freshness probe", "body": "unique marker token " + nonce + " inserted by freshness probe"},
			}
			insertStart := time.Now()
			ix.Insert(d)
			found := false
			for !found && time.Since(insertStart) < 5*time.Second {
				time.Sleep(2 * time.Millisecond)
				res, err := search.Search(ix, search.SearchRequest{Query: nonce, TopK: 5})
				if err != nil {
					addErr("freshness query error: %v", err)
					break
				}
				for _, h := range res.Hits {
					if h.ExtID == id {
						found = true
						break
					}
				}
			}
			if found {
				rep.FreshnessUS.Add(time.Since(insertStart).Microseconds())
			} else {
				addErr("freshness doc %s never became searchable", id)
			}
			ix.Delete(id)
			mu.Lock()
			delete(ledger, id)
			mu.Unlock()
		}
	}()

	time.Sleep(cfg.Duration)
	close(stop)
	wg.Wait()
	<-freshDone

	deadline := time.Now().Add(30 * time.Second)
	var last index.CorpusStats
	for time.Now().Before(deadline) {
		last = ix.Stats()
		if last.LiveDocs == 0 && last.NumDocs == uint64(len(ledger)) && last.Tombstones == 0 && last.Segments == 1 {
			break
		}
		ix.ForceMergeAll()
		time.Sleep(100 * time.Millisecond)
	}

	rep.Inserts = inserts
	rep.Deletes = deletes
	rep.QueriesRun = queries
	elapsed := time.Since(start)
	rep.Elapsed = elapsed
	rep.QPS = float64(queries) / elapsed.Seconds()
	rep.LedgerFinal = len(ledger)
	rep.Stats = last
	rep.MaxSegmentsObsv = int(atomic.LoadInt32(&maxSegs))

	mu.RLock()
	groundN := len(ledger)
	engineN := int(last.NumDocs)
	rep.NExact = groundN == engineN
	engSum := last.SumFieldLens[mustField(schema, "body")]
	rep.SumLenExact = engSum == uint64(sumLenGround)

	terms := make([]string, 0, len(dfGround))
	for t := range dfGround {
		terms = append(terms, t)
	}
	sort.Slice(terms, func(i, j int) bool { return dfGround[terms[i]] > dfGround[terms[j]] })
	sampleCount := 200
	if len(terms) < sampleCount {
		sampleCount = len(terms)
	}
	step := len(terms) / maxInt(1, sampleCount)
	totalTomb := int64(last.Tombstones)
	segs := ix.View()
	for i := 0; i < len(terms); i += maxInt(1, step) {
		t := terms[i]
		expected := int64(dfGround[t])
		var engineDF uint64
		for _, s := range segs {
			if te := s.Lookup(bodyF, t); te != nil {
				engineDF += uint64(te.DF())
			}
		}
		row := DriftRow{Term: t, GroundDF: dfGround[t], EngineDF: engineDF, AbsErr: expected - int64(engineDF)}
		if row.AbsErr < 0 {
			row.AbsErr = -row.AbsErr
		}
		if int64(row.GroundDF) != int64(engineDF) {
			rep.DriftRows = append(rep.DriftRows, row)
		}
		if row.AbsErr > rep.DriftMaxAbsErrDF {
			rep.DriftMaxAbsErrDF = row.AbsErr
		}
	}
	mu.RUnlock()
	rep.DriftToleranceDF = totalTomb
	rep.PurgedExactOK = rep.NExact && rep.SumLenExact && rep.DriftMaxAbsErrDF == 0

	return rep, nil
}

func waitSearchable(ix *index.Index, docs int) {
	deadline := time.Now().Add(120 * time.Second)
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs >= uint64(docs) && st.LiveDocs == 0 {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func (r *StressReport) String() string {
	s := fmt.Sprintf("duration=%s writers=%d readers=%d preload=%d\n", r.Config.Duration.Round(time.Second), r.Config.Writers, r.Config.Readers, r.Config.Preload)
	s += fmt.Sprintf("ops: inserts=%d deletes=%d queries=%d (%.0f q/s)\n", r.Inserts, r.Deletes, r.QueriesRun, r.QPS)
	s += fmt.Sprintf("query latency us: p50=%d p95=%d p99=%d max=%d mean=%.0f (n=%d)\n",
		r.QueryLatencyUS.Percentile(50), r.QueryLatencyUS.Percentile(95), r.QueryLatencyUS.Percentile(99),
		r.QueryLatencyUS.Max(), r.QueryLatencyUS.Mean(), r.QueryLatencyUS.Count())
	s += fmt.Sprintf("freshness us: p50=%d p95=%d p99=%d max=%d (n=%d)\n",
		r.FreshnessUS.Percentile(50), r.FreshnessUS.Percentile(95), r.FreshnessUS.Percentile(99), r.FreshnessUS.Max(), r.FreshnessUS.Count())
	s += fmt.Sprintf("segments final=%d max-observed=%d tombstones=%d live-buffer=%d\n", r.Stats.Segments, r.MaxSegmentsObsv, r.Stats.Tombstones, r.Stats.LiveDocs)
	s += fmt.Sprintf("stats exact under churn: N exact=%v sumLen(body) exact=%v\n", r.NExact, r.SumLenExact)
	s += fmt.Sprintf("df drift after full purge: sampled-mismatched=%d max-abs-err=%d tolerance-bound=%d -> %v\n",
		len(r.DriftRows), r.DriftMaxAbsErrDF, r.DriftToleranceDF, driftVerdict(r))
	for _, e := range r.Errors {
		s += "  ERROR " + e + "\n"
	}
	return s
}

func driftVerdict(r *StressReport) string {
	if r.PurgedExactOK {
		return "EXACT"
	}
	return "MISMATCH"
}
