package bench

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"
	"time"

	"fts/internal/analysis"
	"fts/internal/index"
	"fts/internal/search"
)

func cranSchema() *index.Schema {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	title := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	return index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 1.0, Analyzer: title},
		{Name: "body", Weight: 1.0, Analyzer: stem},
	}, []string{"title", "body"})
}

func BuildCranfieldIndex(c *Cranfield) (*index.Index, error) {
	schema := cranSchema()
	ix := index.NewIndex(schema, nil, index.DefaultOptions())
	batch := make([]*index.Document, 0, 256)
	for _, d := range c.Docs {
		batch = append(batch, &index.Document{
			ExtID:  fmt.Sprintf("%d", d.ID),
			Fields: map[string]string{"title": d.Title, "body": d.Body},
		})
		if len(batch) == 256 {
			ix.InsertBatch(batch)
			batch = batch[:0]
		}
	}
	if len(batch) > 0 {
		ix.InsertBatch(batch)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs == uint64(len(c.Docs)) && st.LiveDocs == 0 {
			return ix, nil
		}
		time.Sleep(10 * time.Millisecond)
	}
	ix.Close()
	return nil, fmt.Errorf("cranfield index failed to become searchable")
}

type SystemResult struct {
	Name    string
	NDCG10  MeanTracker
	NDCG20  MeanTracker
	NDCG100 MeanTracker
	MAP     MeanTracker
	P10     MeanTracker
}

func evalSystem(ix *index.Index, c *Cranfield, judgments map[int]map[int]int, queryIDs []int, scorer search.Scorer, name string) *SystemResult {
	res := &SystemResult{Name: name}
	for _, qid := range queryIDs {
		qtext := c.Queries[qid]
		r, err := search.Search(ix, search.SearchRequest{Query: qtext, TopK: 1000, Scorer: scorer})
		if err != nil {
			continue
		}
		judgedStr := judgments[qid]
		judged := map[string]int{}
		for id, code := range judgedStr {
			judged[fmt.Sprintf("%d", id)] = code
		}
		gains := make([]float64, 0, len(r.Hits))
		binary := make([]bool, 0, len(r.Hits))
		numRel := 0
		allGains := make([]float64, 0, len(judged))
		for docIDStr := range judged {
			g := GainFromCranCode(judged[docIDStr])
			allGains = append(allGains, float64(g))
			if IsRelevantCranCode(judged[docIDStr]) {
				numRel++
			}
		}
		for _, h := range r.Hits {
			code, ok := judged[h.ExtID]
			var g int
			if ok {
				g = GainFromCranCode(code)
				binary = append(binary, IsRelevantCranCode(code))
			} else {
				g = 0
				binary = append(binary, false)
			}
			gains = append(gains, float64(g))
		}
		res.NDCG10.Add(NDCG(gains, allGains, 10))
		res.NDCG20.Add(NDCG(gains, allGains, 20))
		res.NDCG100.Add(NDCG(gains, allGains, 100))
		res.MAP.Add(AP(binary, numRel))
		res.P10.Add(PrecisionAtK(binary, 10))
	}
	return res
}

type RelevanceReport struct {
	Collection string
	NumDocs    int
	NumQueries int
	TuneSize   int
	Systems    []*SystemResult
	BestParams string
}

func RunRelevance(cranDir string, seed int64) (*RelevanceReport, error) {
	c, err := LoadCranfield(cranDir)
	if err != nil {
		return nil, fmt.Errorf("loading cranfield: %w", err)
	}
	ix, err := BuildCranfieldIndex(c)
	if err != nil {
		return nil, err
	}
	defer ix.Close()

	judgments := c.JudgmentsByQuery()
	qids := make([]int, len(c.QueryIDs))
	copy(qids, c.QueryIDs)
	sort.Ints(qids)

	rng := rand.New(rand.NewSource(seed))
	shuffled := make([]int, len(qids))
	copy(shuffled, qids)
	rng.Shuffle(len(shuffled), func(i, j int) { shuffled[i], shuffled[j] = shuffled[j], shuffled[i] })
	tuneQ := shuffled[:len(shuffled)/2]
	testQ := shuffled[len(shuffled)/2:]

	rep := &RelevanceReport{
		Collection: "cranfield-1400",
		NumDocs:    len(c.Docs),
		NumQueries: len(qids),
		TuneSize:   len(tuneQ),
	}

	rep.Systems = append(rep.Systems, evalSystem(ix, c, judgments, testQ, search.TFIDF{}, "tfidf"))
	rep.Systems = append(rep.Systems, evalSystem(ix, c, judgments, testQ, &search.BM25{K1: 1.2, B: 0.75}, "bm25-default"))

	type cfg struct {
		k1, b float64
		tw    float64
	}
	bestScore := -1.0
	var best cfg
	for _, tw := range []float64{1.0, 2.0} {
		ix.Schema.Fields[0].Weight = tw
		for _, k1 := range []float64{0.6, 1.2, 1.5, 2.0, 3.0} {
			for _, b := range []float64{0.0, 0.3, 0.5, 0.75, 0.9} {
				sc := &search.BM25{K1: k1, B: b}
				r := evalSystem(ix, c, judgments, tuneQ, sc, "tune")
				if r.NDCG20.Mean() > bestScore {
					bestScore = r.NDCG20.Mean()
					best = cfg{k1: k1, b: b, tw: tw}
				}
			}
		}
	}
	ix.Schema.Fields[0].Weight = best.tw
	rep.BestParams = fmt.Sprintf("k1=%.2f b=%.2f titleWeight=%.1f", best.k1, best.b, best.tw)
	rep.Systems = append(rep.Systems, evalSystem(ix, c, judgments, testQ, &search.BM25{K1: best.k1, B: best.b}, "bm25-tuned("+rep.BestParams+")"))

	return rep, nil
}

func (r *RelevanceReport) String() string {
	var b strings.Builder
	fmt.Fprintf(&b, "collection=%s docs=%d queries=%d (tune split=%d, eval split=%d)\n",
		r.Collection, r.NumDocs, r.NumQueries, r.TuneSize, r.NumQueries-r.TuneSize)
	fmt.Fprintf(&b, "%-28s %9s %9s %9s %8s %7s\n", "system", "nDCG@10", "nDCG@20", "nDCG@100", "MAP", "P@10")
	for _, s := range r.Systems {
		fmt.Fprintf(&b, "%-28s %9.4f %9.4f %9.4f %8.4f %7.4f\n",
			s.Name, s.NDCG10.Mean(), s.NDCG20.Mean(), s.NDCG100.Mean(), s.MAP.Mean(), s.P10.Mean())
	}
	fmt.Fprintf(&b, "tuned params selected on tune split: %s\n", r.BestParams)
	return b.String()
}
