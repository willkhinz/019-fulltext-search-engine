package bench

import (
	"fmt"
	"math/rand"
	"time"

	"fts/internal/analysis"
	"fts/internal/index"
	"fts/internal/search"
)

type CorrectnessReport struct {
	Docs          int
	SegmentsFinal int
	Queries       int
	Mismatches    int
	Examples      []string
	Elapsed       time.Duration
}

func RunCorrectness(numDocs, numQueries int, seed int64) (*CorrectnessReport, error) {
	start := time.Now()
	schemaStem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schemaTitle := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: schemaTitle},
		{Name: "body", Weight: 1.0, Analyzer: schemaStem},
	}, []string{"title", "body"})

	gen := NewGenerator(seed, 64, 8)
	oracle := NewOracle(schema)

	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 500
	opts.SealPeriod = 100 * time.Millisecond
	opts.MergeTrigger = 5
	opts.MergeMaxFanIn = 4
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()

	batch := make([]*index.Document, 0, 256)
	for i := 0; i < numDocs; i++ {
		d := gen.Doc(i)
		idoc := gen.ToIndexDoc(d)
		ix.Insert(idoc)
		oracle.Add(idoc, schemaStem)
		if len(batch) >= 256 {
			batch = batch[:0]
		}
		_ = batch
	}

	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs == uint64(numDocs) && st.LiveDocs == 0 && st.Segments <= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}

	rng := rand.New(rand.NewSource(seed + 999))
	rep := &CorrectnessReport{Docs: numDocs, SegmentsFinal: ix.SegmentCount()}

	for qi := 0; qi < numQueries; qi++ {
		spec := GenQuerySpec(rng, gen, 0)
		qtext := spec.Render()
		res, err := search.Search(ix, search.SearchRequest{Query: qtext, TopK: numDocs + 1})
		if err != nil {
			return rep, fmt.Errorf("query %d (%q): %w", qi, qtext, err)
		}
		engine := map[string]bool{}
		for _, h := range res.Hits {
			engine[h.ExtID] = true
		}
		want := oracle.EvalAll(spec)
		rep.Queries++
		if len(engine) != len(want) || res.TotalMatches != uint64(len(want)) {
			rep.Mismatches++
			ex := fmt.Sprintf("q=%q engine=%d (total=%d) oracle=%d", qtext, len(engine), res.TotalMatches, len(want))
			rep.Examples = append(rep.Examples, ex)
			continue
		}
		for id := range engine {
			if !want[id] {
				rep.Mismatches++
				rep.Examples = append(rep.Examples, fmt.Sprintf("q=%q extra doc %s in engine results", qtext, id))
				break
			}
		}
		for id := range want {
			if !engine[id] {
				rep.Mismatches++
				rep.Examples = append(rep.Examples, fmt.Sprintf("q=%q missing doc %s from engine results", qtext, id))
				break
			}
		}
		if rep.Mismatches > 0 && len(rep.Examples) > 10 {
			break
		}
	}
	rep.Elapsed = time.Since(start)
	if len(rep.Examples) > 10 {
		rep.Examples = rep.Examples[:10]
	}
	return rep, nil
}

func (r *CorrectnessReport) String() string {
	s := fmt.Sprintf("docs=%d segments=%d queries=%d mismatches=%d elapsed=%s\n",
		r.Docs, r.SegmentsFinal, r.Queries, r.Mismatches, r.Elapsed.Round(time.Millisecond))
	for _, e := range r.Examples {
		s += "  MISMATCH " + e + "\n"
	}
	return s
}
