package search

import (
	"container/heap"
	"sort"
	"time"

	"fts/internal/index"
)

type SearchRequest struct {
	Query       string
	TopK        int
	FacetFields []string
	Scorer      Scorer
}

type Hit struct {
	ExtID string
	Score float64
	Seg   int
	Doc   uint32
}

type Result struct {
	Hits         []Hit
	TotalMatches uint64
	Facets       map[string]map[string]int
	TookMicros   int64
	Scanned      uint64
}

func DefaultBM25() *BM25 { return &BM25{K1: 1.2, B: 0.75} }

type hitHeap []Hit

func (h hitHeap) Len() int      { return len(h) }
func (h hitHeap) Less(i, j int) bool {
	if h[i].Score != h[j].Score {
		return h[i].Score < h[j].Score
	}
	if h[i].Seg != h[j].Seg {
		return h[i].Seg > h[j].Seg
	}
	return h[i].Doc > h[j].Doc
}
func (h hitHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *hitHeap) Push(x interface{}) { *h = append(*h, x.(Hit)) }
func (h *hitHeap) Pop() interface{} {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

func Search(ix *index.Index, req SearchRequest) (*Result, error) {
	start := time.Now()
	scorer := req.Scorer
	if scorer == nil {
		scorer = DefaultBM25()
	}
	topK := req.TopK
	if topK <= 0 {
		topK = 10
	}
	astRoot, err := Parse(req.Query, ix.Schema)
	if err != nil {
		return nil, err
	}
	astRoot = expandDefaults(astRoot, ix.Schema)

	termsByField := map[index.FieldID]map[string]struct{}{}
	astRoot.collectTerms(termsByField)

	res := &Result{Facets: map[string]map[string]int{}}
	facetIdx := make([]int, 0, len(req.FacetFields))
	for _, fname := range req.FacetFields {
		fi := ix.Facets.IndexOf(fname)
		if fi >= 0 {
			facetIdx = append(facetIdx, fi)
			res.Facets[fname] = map[string]int{}
		}
	}

	h := &hitHeap{}
	segs := ix.View()
	nf := ix.Schema.NumFields()

	for segIdx, seg := range segs {
		N := uint64(seg.NumDocs())
		if N == 0 {
			continue
		}
		avgdl := make([]float64, nf)
		for f := 0; f < nf; f++ {
			sum := seg.SumFieldLen(index.FieldID(f))
			if N > 0 && sum > 0 {
				avgdl[f] = float64(sum) / float64(N)
			}
		}
		ec := &evalCtx{seg: seg}
		it := evaluate(astRoot, ec)
		type termProber struct {
			fid index.FieldID
			it  *index.PostingsIter
			df  uint64
		}
		var probers []termProber
		for fid, terms := range termsByField {
			for term := range terms {
				te := seg.Lookup(fid, term)
				if te == nil || te.DF() == 0 {
					continue
				}
				probers = append(probers, termProber{fid: fid, it: index.NewPostingsIter(seg, fid, te), df: uint64(te.DF())})
			}
		}

		for it.Next() {
			doc := it.Doc()
			if seg.IsDeleted(doc) {
				continue
			}
			res.TotalMatches++
			var score float64
			for _, pb := range probers {
				if !pb.it.Advance(doc) || pb.it.Doc() != doc {
					continue
				}
				tf := pb.it.TF()
				if tf == 0 {
					continue
				}
				dl := float64(seg.FieldLen(pb.fid, doc))
				score += specWeight(ix.Schema.Fields[pb.fid]) * scorer.Score(tf, pb.df, N, dl, avgdl[pb.fid])
			}
			for _, fi := range facetIdx {
				fd := seg.Facets(fi)
				if fd == nil {
					continue
				}
				for _, vid := range fd.Of(doc) {
					name := ix.Facets.Name(fi, vid)
					res.Facets[ix.Facets.Names[fi]][name]++
				}
			}
			if len(*h) < topK {
				heap.Push(h, Hit{ExtID: "", Score: score, Seg: segIdx, Doc: doc})
			} else if score > (*h)[0].Score {
				(*h)[0] = Hit{ExtID: "", Score: score, Seg: segIdx, Doc: doc}
				heap.Fix(h, 0)
			}
		}
	}

	final := make([]Hit, h.Len())
	for i := len(final) - 1; i >= 0; i-- {
		hit := heap.Pop(h).(Hit)
		hit.ExtID = segs[hit.Seg].ExtID(hit.Doc)
		final[i] = hit
	}
	sort.SliceStable(final, func(i, j int) bool {
		if final[i].Score != final[j].Score {
			return final[i].Score > final[j].Score
		}
		if final[i].Seg != final[j].Seg {
			return final[i].Seg < final[j].Seg
		}
		return final[i].Doc < final[j].Doc
	})
	res.Hits = final
	res.TookMicros = time.Since(start).Microseconds()
	return res, nil
}

func specWeight(spec index.FieldSpec) float64 {
	if spec.Weight <= 0 {
		return 1.0
	}
	return spec.Weight
}
