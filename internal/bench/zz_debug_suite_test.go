package bench

import (
	"fmt"
	"math/rand"
	"sort"
	"testing"
	"time"

	"fts/internal/analysis"
	"fts/internal/index"
	"fts/internal/search"
)

func buildHarness(t *testing.T, numDocs int, mergeTrigger int) (*index.Index, *Oracle, []GenDoc, *Generator) {
	t.Helper()
	schemaStem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schemaTitle := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: schemaTitle},
		{Name: "body", Weight: 1.0, Analyzer: schemaStem},
	}, []string{"title", "body"})
	gen := NewGenerator(7, 64, 8)
	oracle := NewOracle(schema)
	source := make([]GenDoc, numDocs)
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 400
	opts.SealPeriod = time.Hour
	opts.MergeTrigger = mergeTrigger
	opts.MergeMaxFanIn = 4
	ix := index.NewIndex(schema, nil, opts)
	for i := 0; i < numDocs; i++ {
		d := gen.Doc(i)
		idoc := gen.ToIndexDoc(d)
		ix.Insert(idoc)
		oracle.Add(idoc, schemaStem)
		source[i] = d
	}
	ix.Flush()
	deadline := time.Now().Add(60 * time.Second)
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs == uint64(numDocs) && st.LiveDocs == 0 && st.Segments <= 2 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	return ix, oracle, source, gen
}

func verifyDoc(source []GenDoc, schemaStem *analysis.Analyzer, spec QSpec, id string) bool {
	var n int
	fmt.Sscanf(id, "doc-%d", &n)
	d := source[n]
	var defaults []int
	defaults = append(defaults, 0, 1)
	return verifySpecOnDoc(schemaStem, d, spec, defaults)
}

func verifySpecOnDoc(stem *analysis.Analyzer, d GenDoc, s QSpec, defaults []int) bool {
	toksTitle := stem.Analyze(d.Title)
	toksBody := stem.Analyze(d.Body)
	fieldOK := func(field string) []analysis.Token {
		if field == "" {
			return append(append([]analysis.Token{}, toksTitle...), toksBody...)
		}
		if field == "title" {
			return toksTitle
		}
		return toksBody
	}
	matchAtom := func(text string, field string) bool {
		toks := fieldOK(field)
		pos := map[string][]uint32{}
		for _, tk := range toks {
			pos[tk.Term] = append(pos[tk.Term], uint32(tk.Pos))
		}
		if s.Kind == "term" {
			return len(pos[s.Terms[0]]) > 0
		}
		lists := make([][]uint32, len(s.Terms))
		for i, tt := range s.Terms {
			lists[i] = pos[tt]
			if len(lists[i]) == 0 {
				return false
			}
		}
		if s.Slop <= 0 {
			return hasExactSeqDebug(lists)
		}
		return minSpanDebug(lists, s.Slop)
	}
	switch s.Kind {
	case "matchall":
		return true
	case "term", "phrase":
		return matchAtom(d.Title+d.Body, s.Field)
	case "not":
		return !verifySpecOnDoc(stem, d, s.Kids[0], defaults)
	case "and":
		for _, k := range s.Kids {
			if !verifySpecOnDoc(stem, d, k, defaults) {
				return false
			}
		}
		return true
	case "or":
		for _, k := range s.Kids {
			if verifySpecOnDoc(stem, d, k, defaults) {
				return true
			}
		}
		return false
	}
	return false
}

func runQueryDiff(t *testing.T, ix *index.Index, oracle *Oracle, source []GenDoc, stem *analysis.Analyzer, numQueries int, seed int64, gen *Generator) int {
	t.Helper()
	rng := rand.New(rand.NewSource(seed))
	mismatch := 0
	for qi := 0; qi < numQueries; qi++ {
		spec := GenQuerySpec(rng, gen, 0)
		qtext := spec.Render()
		res, err := search.Search(ix, search.SearchRequest{Query: qtext, TopK: 6000})
		if err != nil {
			t.Fatalf("q %q err %v", qtext, err)
		}
		engine := map[string]bool{}
		for _, h := range res.Hits {
			engine[h.ExtID] = true
		}
		want := oracle.EvalAll(spec)
		var extraIDs, missingIDs []string
		for id := range engine {
			if !want[id] {
				extraIDs = append(extraIDs, id)
			}
		}
		for id := range want {
			if !engine[id] {
				missingIDs = append(missingIDs, id)
			}
		}
		if len(extraIDs) > 0 || len(missingIDs) > 0 {
			mismatch++
			t.Errorf("SUMMARY q=%q kind=%s engine=%d oracle=%d extras=%d missing=%d", qtext, compactSpec(spec), len(engine), len(want), len(extraIDs), len(missingIDs))
			for i, id := range extraIDs {
				if i >= 2 {
					break
				}
				truth := verifyDoc(source, stem, spec, id)
				t.Errorf("   extra %s verified-engine-should-have=%v title=%.50s", id, truth, source[docNumOf(id)].Title)
			}
			for i, id := range missingIDs {
				if i >= 2 {
					break
				}
				truth := verifyDoc(source, stem, spec, id)
				t.Errorf("   missing %s verified-engine-should-have=%v title=%.50s", id, truth, source[docNumOf(id)].Title)
			}
			if mismatch >= 4 {
				return mismatch
			}
		}
	}
	t.Logf("queries=%d mismatches=%d", numQueries, mismatch)
	return mismatch
}

func TestCorrectnessSmall(t *testing.T) {
	ix, oracle, source, gen := buildHarness(t, 5000, 1<<30)
	defer ix.Close()
	st := ix.Stats()
	t.Logf("stats: segs=%d postings=%d raw=%d", st.Segments, st.BytesPostings, st.BytesRawEstimate)
	runQueryDiff(t, ix, oracle, source, analysis.NewAnalyzer(analysis.FieldConfig{Stem: true}), 300, 1006, gen)
}

func TestIndexIntegrity(t *testing.T) {
	numDocs := 3000
	schemaStem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schemaTitle := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: schemaTitle},
		{Name: "body", Weight: 1.0, Analyzer: schemaStem},
	}, []string{"title", "body"})
	gen := NewGenerator(7, 64, 8)
	sourceTitle := make([]map[string]bool, numDocs)
	sourceBody := make([]map[string]bool, numDocs)
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 400
	opts.SealPeriod = time.Hour
	opts.MergeTrigger = 1 << 30
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()
	for i := 0; i < numDocs; i++ {
		d := gen.Doc(i)
		ix.Insert(gen.ToIndexDoc(d))
		st := map[string]bool{}
		for _, tk := range schemaStem.Analyze(d.Title) {
			st[tk.Term] = true
		}
		sourceTitle[i] = st
		sb := map[string]bool{}
		for _, tk := range schemaStem.Analyze(d.Body) {
			sb[tk.Term] = true
		}
		sourceBody[i] = sb
	}
	ix.Flush()
	for ix.Stats().NumDocs < uint64(numDocs) || ix.Stats().LiveDocs > 0 {
		time.Sleep(10 * time.Millisecond)
	}
	segs := ix.View()
	titleF := mustField(schema, "title")
	bodyF := mustField(schema, "body")
	bad := 0
	checked := 0
	for _, seg := range segs {
		numOf := make([]int, seg.RawNumDocs())
		for d := uint32(0); d < seg.RawNumDocs(); d++ {
			var n int
			fmt.Sscanf(seg.ExtID(d), "doc-%d", &n)
			numOf[d] = n
		}
		for fid, srcSet := range map[index.FieldID][]map[string]bool{titleF: sourceTitle, bodyF: sourceBody} {
			for term, te := range seg.Terms(fid) {
				it := index.NewPostingsIter(seg, fid, te)
				for it.Next() {
					d := numOf[it.Doc()]
					checked++
					if !srcSet[d][term] {
						if bad < 10 {
							t.Errorf("posting claims doc %d field %d has %q but source says no", d, fid, term)
						}
						bad++
					}
				}
			}
		}
	}
	t.Logf("postings checked=%d bad=%d", checked, bad)
	if bad > 0 {
		t.Fatal("integrity violated")
	}
}

func docNumOf(id string) int {
	var n int
	fmt.Sscanf(id, "doc-%d", &n)
	return n
}

func hasExactSeqDebug(lists [][]uint32) bool {
	first := lists[0]
	for _, start := range first {
		ok := true
		for off := 1; off < len(lists); off++ {
			want := start + uint32(off)
			found := false
			for _, p := range lists[off] {
				if p == want {
					found = true
					break
				}
			}
			if !found {
				ok = false
				break
			}
		}
		if ok {
			return true
		}
	}
	return false
}

func minSpanDebug(lists [][]uint32, slop int) bool {
	type ev struct {
		p uint32
		t int
	}
	var events []ev
	for ti, l := range lists {
		for _, p := range l {
			events = append(events, ev{p, ti})
		}
	}
	sort.Slice(events, func(i, j int) bool { return events[i].p < events[j].p })
	k := len(lists)
	count := make([]int, k)
	covered := 0
	left := 0
	best := int64(1 << 62)
	for right := 0; right < len(events); right++ {
		count[events[right].t]++
		if count[events[right].t] == 1 {
			covered++
		}
		for covered == k {
			span := int64(events[right].p) - int64(events[left].p)
			if span < best {
				best = span
			}
			count[events[left].t]--
			if count[events[left].t] == 0 {
				covered--
			}
			left++
		}
		if best <= int64(slop) {
			return true
		}
	}
	return false
}

func compactSpec(s QSpec) string {
	switch s.Kind {
	case "term":
		return fmt.Sprintf("term(%s,%v)", s.Field, s.Terms)
	case "phrase":
		return fmt.Sprintf("phrase(%s,%v,slop=%d)", s.Field, s.renderWords(), s.Slop)
	case "not":
		return "not(" + compactSpec(s.Kids[0]) + ")"
	case "and", "or":
		out := s.Kind + "("
		for _, k := range s.Kids {
			out += compactSpec(k) + ","
		}
		return out + ")"
	}
	return "*"
}

func TestProbeDoc642(t *testing.T) {
	ix, oracle, _, gen := buildHarness(t, 5000, 1<<30)
	defer ix.Close()
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	d := gen.Doc(642)
	toksT := stem.Analyze(d.Title)
	toksB := stem.Analyze(d.Body)
	has := func(toks []analysis.Token, want string) bool {
		for _, tk := range toks {
			if tk.Term == want {
				return true
			}
		}
		return false
	}
	t.Logf("gen.Doc(642) title has bene=%v body has bene=%v title=%q", has(toksT, "bene"), has(toksB, "bene"), d.Title)
	found := -1
	for i := range oracle.ids {
		if oracle.ids[i] == "doc-000000642" {
			found = i
		}
	}
	if found >= 0 {
		od := oracle.docs[found]
		t.Logf("oracle title[bene]=%v body[bene]=%v", od.fields[0]["bene"], od.fields[1]["bene"])
	}
	segs := ix.View()
	for si, seg := range segs {
		for dd := uint32(0); dd < seg.RawNumDocs(); dd++ {
			if seg.ExtID(dd) == "doc-000000642" {
				for f, fname := range []string{"title", "body"} {
					te := seg.Lookup(index.FieldID(f), "bene")
					if te == nil {
						continue
					}
					it := index.NewPostingsIter(seg, index.FieldID(f), te)
					for it.Next() {
						if it.Doc() == dd {
							t.Logf("ENGINE seg%d %s HAS doc pos=%v", si, fname, it.Positions())
						}
					}
				}
			}
		}
	}
}

func TestProbeNOTExtras(t *testing.T) {
	ix, oracle, _, _ := buildHarness(t, 5000, 1<<30)
	defer ix.Close()
	spec := QSpec{Kind: "not", Kids: []QSpec{{Kind: "term", Field: "", Terms: []string{"bene"}}}}
	res, err := search.Search(ix, search.SearchRequest{Query: spec.Render(), TopK: 6000})
	if err != nil {
		t.Fatal(err)
	}
	engine := map[string]bool{}
	for _, h := range res.Hits {
		engine[h.ExtID] = true
	}
	want := oracle.EvalAll(spec)
	var extras []string
	for id := range engine {
		if !want[id] {
			extras = append(extras, id)
		}
	}
	t.Logf("extras=%d", len(extras))
	titleF := mustField(ixSchema(), "title")
	bodyF := mustField(ixSchema(), "body")
	for _, id := range extras {
		inOracle := false
		for i := range oracle.ids {
			if oracle.ids[i] == id {
				od := oracle.docs[i]
				inOracle = len(od.fields[int(titleF)]["bene"]) > 0 || len(od.fields[int(bodyF)]["bene"]) > 0
				break
			}
		}
		inEngine := false
		segs := ix.View()
		for si, seg := range segs {
			for f, fid := range []index.FieldID{titleF, bodyF} {
				te := seg.Lookup(fid, "bene")
				if te == nil {
					continue
				}
				it := index.NewPostingsIter(seg, fid, te)
				for it.Next() {
					if seg.ExtID(it.Doc()) == id {
						inEngine = true
						t.Logf("%s engine seg%d field%d pos=%v", id, si, f, it.Positions())
					}
				}
			}
		}
		t.Logf("%s oracleHasBene=%v engineHasBene=%v", id, inOracle, inEngine)
		if len(extras) > 6 {
			break
		}
	}
}

func ixSchema() *index.Schema {
	return index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})},
		{Name: "body", Weight: 1.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})},
	}, []string{"title", "body"})
}

var _ = search.Search

func TestProbeNestedNOT(t *testing.T) {
	ix, _, _, _ := buildHarness(t, 5000, 1<<30)
	defer ix.Close()
	q := `(NOT ((NOT body:"recommending website") OR bank OR (* OR recommended)))`
	res, err := search.Search(ix, search.SearchRequest{Query: q, TopK: 6000})
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("total=%d", res.TotalMatches)
	segs := ix.View()
	for _, h := range res.Hits {
		for si, seg := range segs {
			for dd := uint32(0); dd < seg.RawNumDocs(); dd++ {
				if seg.ExtID(dd) == h.ExtID {
					t.Logf("leak %s seg%d local=%d rawdocs=%d", h.ExtID, si, dd, seg.RawNumDocs())
				}
			}
		}
		break
	}

	schemaStem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	_ = schemaStem
	var leakLocal uint32
	var leakSeg *index.Segment
	found := false
	for si, seg := range segs {
		for dd := uint32(0); dd < seg.RawNumDocs(); dd++ {
			if !found {
				for _, h := range res.Hits {
					if seg.ExtID(dd) == h.ExtID {
						leakLocal, leakSeg, found = dd, seg, true
						_ = si
						break
					}
				}
			}
		}
	}
	if !found {
		t.Log("no leak to inspect")
		return
	}
	all := index.NewAllIter(leakSeg)
	sub := evaluateQueryForProbe(ix, leakSeg, `(NOT body:"recommending website") OR bank OR (* OR recommended)`)
	subOK := sub.Next()
	t.Logf("prime sub=%v doc=%d", subOK, func() uint32 { if subOK { return sub.Doc() }; return 9999 }())
	steps := 0
	for all.Next() {
		doc := all.Doc()
		for subOK && sub.Doc() < doc {
			subOK = sub.Advance(doc)
		}
		if subOK && sub.Doc() == doc {
			if doc == leakLocal {
				t.Logf("LEAK DOC %d IS MATCHED BY SUB?? sub.Doc=%d", doc, sub.Doc())
			}
			continue
		}
		if doc == leakLocal {
			t.Logf("emitting leak at %d with subOK=%v subDoc=%d", doc, subOK, func() uint32 { if subOK { return sub.Doc() }; return 8888 }())
		}
		steps++
		if steps > 3 && doc > leakLocal {
			break
		}
	}
}

func evaluateQueryForProbe(ix *index.Index, seg *index.Segment, q string) index.DocIterator {
	root, err := search.Parse(q, ix.Schema)
	if err != nil {
		panic(err)
	}
	root = search.ExpandDefaultsForProbe(root, ix.Schema)
	return search.EvaluateForProbe(root, &search.EvalCtxForProbe{Seg: seg})
}
