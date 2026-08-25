package search

import (
	"fmt"
	"testing"
	"time"

	"fts/internal/analysis"
	"fts/internal/index"
)

func TestPhraseControlled(t *testing.T) {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{{Name: "body", Weight: 1.0, Analyzer: stem}}, []string{"body"})
	opts := index.DefaultOptions()
	opts.SealThresholdDocs = 1000
	opts.MergeTrigger = 1 << 30
	opts.SealPeriod = time.Hour
	ix := index.NewIndex(schema, nil, opts)
	defer ix.Close()
	docs := []string{
		"x crowd enough y",
		"a crowd b enough",
		"crowd enough",
		"enough crowd",
		"crowdy enoughing c",
		"c enough crowd d",
	}
	for i := 0; i < 300; i++ {
		var body string
		if i < len(docs) {
			body = docs[i]
		} else {
			body = fmt.Sprintf("filler%d text row %d", i%7, i)
		}
		ix.Insert(&index.Document{ExtID: fmt.Sprintf("t%d", i), Fields: map[string]string{"body": body}})
		if (i+1)%3 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()
	for ix.Stats().LiveDocs > 0 {
	}
	for _, q := range []string{`"crowd enough"`, `"crowd enough"~1`, `"crowd enough"~2`, `"enough crowd"`} {
		r, err := Search(ix, SearchRequest{Query: q, TopK: 10})
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, h := range r.Hits {
			got = append(got, h.ExtID)
		}
		t.Logf("q=%-24s hits=%v", q, got)
	}
}


