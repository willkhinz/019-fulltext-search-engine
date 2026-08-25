package search

import (
	"fmt"
	"testing"

	"fts/internal/analysis"
	"fts/internal/index"
)

func TestStarNotLeak(t *testing.T) {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{{Name: "body", Weight: 1.0, Analyzer: stem}}, []string{"body"})
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 1 << 30
	opts.SealPeriod = 1 << 40
	opts.MergeTrigger = 1 << 30
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()
	for i := 0; i < 40; i++ {
		txt := fmt.Sprintf("item %d filler", i)
		if i%7 == 3 {
			txt += " recommending website"
		}
		ix.Insert(&index.Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": txt}})
		if (i+1)%4 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()
	for _, q := range []string{"*", "NOT *", "(NOT (* OR bank))", "NOT bank", "(NOT ((NOT body:\"recommending website\") OR bank OR (* OR recommended)))"} {
		r, err := Search(ix, SearchRequest{Query: q, TopK: 100})
		if err != nil {
			t.Fatalf("%q: %v", q, err)
		}
		fmt.Printf("q=%-70s total=%d\n", q, r.TotalMatches)
	}
}
