package bench

import (
	"fmt"
	"sort"
	"time"

	"fts/internal/index"
)

type IntersectionRow struct {
	NumDocs       int     `json:"num_docs"`
	Label         string  `json:"label"`
	TermA         string  `json:"term_a"`
	TermB         string  `json:"term_b"`
	DfA           int     `json:"df_a"`
	DfB           int     `json:"df_b"`
	Matches       int     `json:"matches"`
	EngineNS      float64 `json:"engine_ns"`
	NaiveNS       float64 `json:"naive_ns"`
	SkipSpeedup   float64 `json:"skip_speedup"`
	NestedNS      float64 `json:"nested_ns"`
	NestedSpeedup float64 `json:"nested_speedup"`
}

type IntersectionReport struct {
	Rows             []IntersectionRow
	CompressionRatio float64
	RawBytes         int64
	CompressedBytes  int64
}

func countIntersect(a, b *index.PostingsIter) int {
	n := 0
	okA := a.Next()
	okB := b.Next()
	for okA && okB {
		da, db := a.Doc(), b.Doc()
		if da == db {
			n++
			okA = a.Next()
			okB = b.Next()
		} else if da < db {
			okA = a.Advance(db)
		} else {
			okB = b.Advance(da)
		}
	}
	return n
}

func naiveIntersect(A, B []uint32) int {
	n := 0
	i, j := 0, 0
	for i < len(A) && j < len(B) {
		switch {
		case A[i] == B[j]:
			n++
			i++
			j++
		case A[i] < B[j]:
			i++
		default:
			j++
		}
	}
	return n
}

func nestedIntersect(A, B []uint32) int {
	n := 0
	for _, a := range A {
		for _, b := range B {
			if b == a {
				n++
			}
		}
	}
	return n
}

func RunIntersection(numDocs int, seed int64, reps int, allowNested bool) (*IntersectionReport, error) {
	gen := NewGenerator(seed, 64, 8)
	schema := makeBenchSchema()
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = numDocs + 1
	opts.SealPeriod = time.Hour
	opts.MergeTrigger = 1 << 30
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()

	batch := make([]*index.Document, 0, 4096)
	for i := 0; i < numDocs; i++ {
		batch = append(batch, gen.ToIndexDoc(gen.Doc(i)))
		if len(batch) == 4096 {
			ix.InsertBatch(batch)
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		ix.InsertBatch(batch)
	}
	segs := ix.View()
	if len(segs) != 1 {
		return nil, fmt.Errorf("expected single segment, got %d", len(segs))
	}
	seg := segs[0]

	body := mustField(schema, "body")
	type cand struct {
		term string
		df   int
	}
	var cands []cand
	for term, te := range seg.Terms(body) {
		cands = append(cands, cand{term, int(te.DF())})
	}
	sort.Slice(cands, func(i, j int) bool { return cands[i].df < cands[j].df })
	pickNear := func(target int) (string, int) {
		bestD := int64(1 << 62)
		bestTerm := ""
		bestDF := 0
		for _, cd := range cands {
			if cd.df <= 10 {
				continue
			}
			d := int64(cd.df - target)
			if d < 0 {
				d = -d
			}
			if d < bestD {
				bestD = d
				bestTerm = cd.term
				bestDF = cd.df
			}
		}
		return bestTerm, bestDF
	}
	midTarget := numDocs / 100
	rareTarget := numDocs / 5000
	tA, dfA := pickNear(midTarget)
	tB, dfB := pickNear(midTarget / 2)
	tRare, dfRare := pickNear(rareTarget)
	if tRare == "" {
		tRare, dfRare = pickNear(dfA / 20)
	}

	rep := &IntersectionReport{
		CompressedBytes: seg.BytesPostings(),
		RawBytes:        seg.BytesRawEstimate(),
	}
	if rep.RawBytes > 0 {
		rep.CompressionRatio = float64(rep.CompressedBytes) / float64(rep.RawBytes)
	}

	pairs := []struct {
		label, a, b string
		dfA, dfB    int
	}{
		{"mid×mid", tA, tB, dfA, dfB},
		{"rare×mid", tRare, tA, dfRare, dfA},
	}
	for _, p := range pairs {
		if p.a == "" || p.b == "" || p.a == p.b {
			continue
		}
		row := IntersectionRow{
			NumDocs: numDocs,
			Label:   p.label,
			TermA:   p.a,
			TermB:   p.b,
			DfA:     p.dfA,
			DfB:     p.dfB,
		}
		teA := seg.Lookup(body, p.a)
		teB := seg.Lookup(body, p.b)
		if teA == nil || teB == nil {
			continue
		}

		repsHere := reps
		expected := int64(p.dfA) * int64(p.dfB)

		start := time.Now()
		matches := 0
		for r := 0; r < repsHere; r++ {
			matches += countIntersect(index.NewPostingsIter(seg, body, teA), index.NewPostingsIter(seg, body, teB))
		}
		engineTotal := time.Since(start)
		row.Matches = matches / repsHere

		A := materialize(index.NewPostingsIter(seg, body, teA))
		B := materialize(index.NewPostingsIter(seg, body, teB))

		start = time.Now()
		nm := 0
		for r := 0; r < repsHere; r++ {
			nm += naiveIntersect(A, B)
		}
		naiveTotal := time.Since(start)
		if nm/repsHere != row.Matches {
			return rep, fmt.Errorf("naive/engine mismatch %d vs %d", nm/repsHere, row.Matches)
		}

		row.EngineNS = float64(engineTotal.Nanoseconds()) / float64(repsHere)
		row.NaiveNS = float64(naiveTotal.Nanoseconds()) / float64(repsHere)
		row.SkipSpeedup = row.NaiveNS / row.EngineNS

		if allowNested && expected <= 3e7 {
			nestedReps := 1
			if expected <= 1e6 {
				nestedReps = repsHere
			}
			start = time.Now()
			qm := 0
			for r := 0; r < nestedReps; r++ {
				qm += nestedIntersect(A, B)
			}
			total := time.Since(start)
			if qm/nestedReps != row.Matches {
				return rep, fmt.Errorf("nested/engine mismatch")
			}
			row.NestedNS = float64(total.Nanoseconds()) / float64(nestedReps)
			row.NestedSpeedup = row.NestedNS / row.EngineNS
		}
		rep.Rows = append(rep.Rows, row)
	}
	return rep, nil
}

func materialize(it *index.PostingsIter) []uint32 {
	var out []uint32
	for it.Next() {
		out = append(out, it.Doc())
	}
	return out
}

func (r *IntersectionReport) String() string {
	s := fmt.Sprintf("postings bytes: compressed=%d raw-estimate=%d ratio=%.3f\n", r.CompressedBytes, r.RawBytes, r.CompressionRatio)
	s += fmt.Sprintf("%-8s %-14s %10s %10s %9s %12s %11s %12s %11s\n",
		"docs", "pair", "dfA", "dfB", "matches", "engine-ns", "naive-ns", "skip-gain", "nested-ns")
	for _, row := range r.Rows {
		nested := "-"
		gain := fmt.Sprintf("%.1fx", row.SkipSpeedup)
		if row.NestedNS > 0 {
			nested = fmt.Sprintf("%.0f", row.NestedNS)
			gain = fmt.Sprintf("%.1fx/%.0fx", row.SkipSpeedup, row.NestedSpeedup)
		}
		s += fmt.Sprintf("%-8d %-14s %10d %10d %9d %12.0f %11.0f %12s %12s\n",
			row.NumDocs, row.Label+" "+row.TermA+"/"+row.TermB, row.DfA, row.DfB, row.Matches,
			row.EngineNS, row.NaiveNS, gain, nested)
	}
	return s
}
