package bench

import (
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"time"

	"fts/internal/index"
	"fts/internal/search"
)

type ScaleConfig struct {
	NumDocs    int
	BatchSize  int
	Warmup     int
	Queries    int
	Concurrent int
	TopK       int
	Seed       int64
	GenTopics  int
}

func DefaultScaleConfig() ScaleConfig {
	return ScaleConfig{
		NumDocs:    1_000_000,
		BatchSize:  8192,
		Warmup:     500,
		Queries:    10_000,
		Concurrent: 8,
		TopK:       10,
		Seed:       1234,
		GenTopics:  256,
	}
}

type KindStats struct {
	Count  int
	P50US  int64
	P95US  int64
	P99US  int64
	MaxUS  int64
	MeanUS float64
}

type ScaleReport struct {
	Config           ScaleConfig
	BuildTime        time.Duration
	IndexStats       index.CorpusStats
	CompressionRatio float64
	PeakRSSMB        float64
	Overall          *Latencies
	ByKind           map[string]*Latencies
	ConcurrentQPS    float64
	ConcurrentP99US  int64
	TotalMatchesAvg  float64
}

func RunScale(cfg ScaleConfig) (*ScaleReport, error) {
	gen := NewGenerator(cfg.Seed, cfg.GenTopics, 16)
	schema := makeBenchSchema()
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 262_144
	opts.SealPeriod = 500 * time.Millisecond
	opts.MergeTrigger = 8
	opts.MergeMaxFanIn = 6
	ix := index.NewIndex(schema, nil, opts)

	rep := &ScaleReport{Config: cfg, Overall: &Latencies{}, ByKind: map[string]*Latencies{}}
	var peakRSS uint64
	stopRSS := make(chan struct{})
	var rssWG sync.WaitGroup
	rssWG.Add(1)
	go func() {
		defer rssWG.Done()
		t := time.NewTicker(500 * time.Millisecond)
		defer t.Stop()
		for {
			select {
			case <-stopRSS:
				return
			case <-t.C:
				var ms runtime.MemStats
				runtime.ReadMemStats(&ms)
				if ms.Sys > peakRSS {
					peakRSS = ms.Sys
				}
			}
		}
	}()

	buildStart := time.Now()
	batch := make([]*index.Document, 0, cfg.BatchSize)
	for i := 0; i < cfg.NumDocs; i++ {
		batch = append(batch, gen.ToIndexDoc(gen.Doc(i)))
		if len(batch) == cfg.BatchSize {
			ix.InsertBatch(batch)
			batch = batch[:0]
		}
		if i > 0 && i%(cfg.NumDocs/10+1) == 0 {
			fmt.Printf("  indexed %d/%d docs (%s elapsed)\n", i, cfg.NumDocs, time.Since(buildStart).Round(time.Second))
		}
	}
	if len(batch) > 0 {
		ix.InsertBatch(batch)
	}

	deadline := time.Now().Add(30 * time.Minute)
	lastProgress := time.Now()
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs == uint64(cfg.NumDocs) && st.LiveDocs == 0 && st.Segments <= opts.MergeTrigger {
			break
		}
		if time.Since(lastProgress) > 30*time.Second {
			fmt.Printf("  settling: numdocs=%d live=%d segs=%d tombstones=%d\n", st.NumDocs, st.LiveDocs, st.Segments, st.Tombstones)
			lastProgress = time.Now()
		}
		time.Sleep(200 * time.Millisecond)
	}
	rep.BuildTime = time.Since(buildStart)
	rep.IndexStats = ix.Stats()
	if rep.IndexStats.BytesRawEstimate > 0 {
		rep.CompressionRatio = float64(rep.IndexStats.BytesPostings) / float64(rep.IndexStats.BytesRawEstimate)
	}

	queryCases := gen.ScaleQueryMix(cfg.Warmup + cfg.Queries)
	for i := 0; i < cfg.Warmup; i++ {
		search.Search(ix, search.SearchRequest{Query: queryCases[i].Text, TopK: cfg.TopK})
	}

	var matchSum uint64
	var matchN uint64
	for i := 0; i < cfg.Queries; i++ {
		qc := queryCases[cfg.Warmup+i]
		t0 := time.Now()
		res, err := search.Search(ix, search.SearchRequest{Query: qc.Text, TopK: cfg.TopK})
		us := time.Since(t0).Microseconds()
		if err != nil {
			continue
		}
		rep.Overall.Add(us)
		lk, ok := rep.ByKind[qc.Kind]
		if !ok {
			lk = &Latencies{}
			rep.ByKind[qc.Kind] = lk
		}
		lk.Add(us)
		matchSum += res.TotalMatches
		matchN++
	}
	rep.TotalMatchesAvg = float64(matchSum) / maxFloat(1, float64(matchN))

	stopCh := make(chan struct{})
	var wg sync.WaitGroup
	var concQueries uint64
	concStart := time.Now()
	perThread := cfg.Queries / maxInt(1, cfg.Concurrent)
	concLat := &Latencies{}
	for t := 0; t < cfg.Concurrent; t++ {
		wg.Add(1)
		go func(t int) {
			defer wg.Done()
			rngBase := cfg.Warmup + (t*7919)%(maxInt(1, cfg.Queries-cfg.Warmup))
			for i := 0; i < perThread; i++ {
				select {
				case <-stopCh:
					return
				default:
				}
				qc := queryCases[(rngBase+i)%len(queryCases)]
				t0 := time.Now()
				res, err := search.Search(ix, search.SearchRequest{Query: qc.Text, TopK: cfg.TopK})
				if err != nil || res == nil {
					continue
				}
				concLat.Add(time.Since(t0).Microseconds())
				atomicAddUint64(&concQueries, 1)
			}
		}(t)
	}
	wg.Wait()
	wall := time.Since(concStart)
	close(stopCh)
	rep.ConcurrentQPS = float64(concQueries) / wall.Seconds()
	rep.ConcurrentP99US = concLat.Percentile(99)

	close(stopRSS)
	rssWG.Wait()
	rep.PeakRSSMB = float64(peakRSS) / (1024 * 1024)
	ix.Close()
	return rep, nil
}

func atomicAddUint64(p *uint64, v uint64) { atomic.AddUint64(p, v) }

func maxFloat(a, b float64) float64 {
	if a > b {
		return a
	}
	return b
}

func (r *ScaleReport) String() string {
	s := fmt.Sprintf("config: docs=%d topics=%d topK=%d queries=%d threads=%d\n",
		r.Config.NumDocs, r.Config.GenTopics, r.Config.TopK, r.Config.Queries, r.Config.Concurrent)
	s += fmt.Sprintf("build: %s (%.0f docs/s)\n", r.BuildTime.Round(time.Millisecond), float64(r.Config.NumDocs)/r.BuildTime.Seconds())
	st := r.IndexStats
	s += fmt.Sprintf("index: docs=%d segments=%d postings-compressed=%.1fMB raw-estimate=%.1fMB ratio=%.3f peak-rss=%.0fMB\n",
		st.NumDocs, st.Segments, mb(st.BytesPostings), mb(st.BytesRawEstimate), r.CompressionRatio, r.PeakRSSMB)
	s += fmt.Sprintf("query latency us (sequential): p50=%d p90=%d p95=%d p99=%d p99.9=%d max=%d mean=%.1f n=%d avg-matches=%.1f\n",
		r.Overall.Percentile(50), r.Overall.Percentile(90), r.Overall.Percentile(95), r.Overall.Percentile(99),
		r.Overall.Percentile(99.9), r.Overall.Max(), r.Overall.Mean(), r.Overall.Count(), r.TotalMatchesAvg)
	kinds := []string{}
	for k := range r.ByKind {
		kinds = append(kinds, k)
	}
	sortStrings(kinds)
	for _, k := range kinds {
		l := r.ByKind[k]
		s += fmt.Sprintf("  %-8s p50=%6d p95=%6d p99=%6d max=%7d mean=%8.1f n=%d\n",
			k, l.Percentile(50), l.Percentile(95), l.Percentile(99), l.Max(), l.Mean(), l.Count())
	}
	s += fmt.Sprintf("concurrent (%d threads): %.0f q/s, p99=%dus\n", r.Config.Concurrent, r.ConcurrentQPS, r.ConcurrentP99US)
	return s
}

func mb(b int64) float64 { return float64(b) / (1024 * 1024) }

func sortStrings(s []string) {
	for i := 1; i < len(s); i++ {
		for j := i; j > 0 && s[j] < s[j-1]; j-- {
			s[j], s[j-1] = s[j-1], s[j]
		}
	}
}
