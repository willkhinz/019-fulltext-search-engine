package search

import (
	"fmt"
	"testing"

	"fts/internal/analysis"
	"fts/internal/index"
)

func TestBoolProbeMultiField(t *testing.T) {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 1.0, Analyzer: stem},
		{Name: "body", Weight: 1.0, Analyzer: stem},
	}, []string{"title", "body"})
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 1 << 30
	opts.SealPeriod = 1 << 40
	opts.MergeTrigger = 1 << 30
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()

	type row struct{ title, body string }
	rows := []row{
		{title: "bad absolut", body: "noise"},
		{title: "bad", body: "absolut"},
		{body: "bad absolut"},
		{title: "absolut", body: "bad"},
		{body: "bene"},
		{title: "bene", body: "x"},
		{body: "nothing here"},
	}
	for i, r := range rows {
		ix.Insert(&index.Document{
			ExtID:  fmt.Sprintf("d%d", i),
			Fields: map[string]string{"title": r.title, "body": r.body},
		})
		if (i+1)%3 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()
	for ix.Stats().LiveDocs > 0 {
	}

	for i := 0; i < 400; i++ {
		body := fmt.Sprintf("bad absolut w%d bad more absolut tail%d", i%11, i%13)
		title := fmt.Sprintf("t%d", i)
		if i%17 == 0 {
			title += " bene"
		}
		ix.Insert(&index.Document{
			ExtID:  fmt.Sprintf("b%d", i),
			Fields: map[string]string{"title": title, "body": body},
		})
		if (i+1)%9 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()

	r, _ := Search(ix, SearchRequest{Query: "bad AND absolute", TopK: 10000})
	wantTotal := 404
		if r.TotalMatches != uint64(wantTotal) {
		var missing []string
		got := map[string]bool{}
		for _, h := range r.Hits {
			got[h.ExtID] = true
		}
		for i := 0; i < 400; i++ {
			id := fmt.Sprintf("b%d", i)
			if !got[id] {
				missing = append(missing, id)
			}
		}
		t.Fatalf("AND total=%d want=%d missing=%v", r.TotalMatches, wantTotal, missing[:minInt(10, len(missing))])
	}
	t.Log("multi-block AND clean")

	r2, _ := Search(ix, SearchRequest{Query: "(NOT bening)", TopK: 10000})
	wantNot := 407 - ((399/17 + 1) + 2)
	if r2.TotalMatches != uint64(wantNot) {
		t.Fatalf("NOT total=%d want=%d", r2.TotalMatches, wantNot)
	}
	t.Log("multi-block NOT clean")
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func keysOf(m map[string]bool) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}
