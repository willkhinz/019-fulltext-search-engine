package search

import (
	"fmt"
	"testing"

	"fts/internal/analysis"
	"fts/internal/index"
)

func TestNestedStarLeak(t *testing.T) {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{{Name: "body", Weight: 1.0, Analyzer: stem}}, []string{"body"})
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 1 << 30
	opts.SealPeriod = 1 << 40
	opts.MergeTrigger = 1 << 30
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()
	n := 800
	for i := 0; i < n; i++ {
		body := fmt.Sprintf("w%d item%d tail", i%37, i)
		switch {
		case i%53 == 0:
			body += " recommending website"
		case i%29 == 0:
			body += " bank"
		case i%31 == 0:
			body += " recommended"
		}
		ix.Insert(&index.Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": body}})
		if (i+1)%40 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()

	q := `(NOT ((NOT body:"recommending website") OR bank OR (* OR recommended)))`
	r, err := Search(ix, SearchRequest{Query: q, TopK: n})
	if err != nil {
		t.Fatal(err)
	}
	if r.TotalMatches != 0 {
		segs := ix.View()
		var leakSeg *index.Segment
		var leakLocal uint32
		found := false
		for _, seg := range segs {
			if found {
				break
			}
			for dd := uint32(0); dd < seg.RawNumDocs(); dd++ {
				if seg.ExtID(dd) == "d30" {
					leakSeg, leakLocal, found = seg, dd, true
					break
				}
			}
		}
		t.Logf("leakseg local=%d rawdocs=%d", leakLocal, leakSeg.RawNumDocs())
		fid := index.FieldID(0)
		bankTE := leakSeg.Lookup(fid, "bank")
		itB := index.NewPostingsIter(leakSeg, fid, bankTE)
		var bankDocs []uint32
		for itB.Next() {
			bankDocs = append(bankDocs, itB.Doc())
		}
		t.Logf("bank postings in seg: %v", bankDocs)
		all := index.NewAllIter(leakSeg)
		root, _ := Parse(`(NOT body:"recommending website") OR bank OR (* OR recommended)`, ix.Schema)
		root = ExpandDefaultsForProbe(root, ix.Schema)
		sub := EvaluateForProbe(root, &EvalCtxForProbe{Seg: leakSeg})
		subOK := sub.Next()
		prev := ^uint32(0)
		for all.Next() {
			doc := all.Doc()
			for subOK && sub.Doc() < doc {
				t.Logf("advance sub %d -> %d", doc, func() uint32 { if sub.Advance(doc) { return sub.Doc() }; return 999999 }())
				_ = prev
				subOK = sub.Advance(doc)
			}
			if subOK && sub.Doc() == doc {
				if doc == leakLocal {
					t.Logf("d30 matched by inner OR at doc=%d", doc)
				}
				continue
			}
			if doc == leakLocal || (doc >= leakLocal-2 && doc <= leakLocal+2) {
				t.Logf("doc %d emitted-as-leak subOK=%v subDoc=%d", doc, subOK, func() uint32 {
					if !subOK {
						return 888888
					}
					return sub.Doc()
				}())
			}
		}
		t.Fatalf("total=%d want=0 (see probe)", r.TotalMatches)
	}
	t.Log("nested clean")
}

func minInt2(a, b int) int {
	if a < b {
		return a
	}
	return b
}
