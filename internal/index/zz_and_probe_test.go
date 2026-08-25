package index

import (
	"fmt"
	"testing"
	"time"

	"fts/internal/analysis"
)

func TestMultiSegmentTermProbe(t *testing.T) {
	schema := NewSchema([]FieldSpec{{Name: "body", Weight: 1.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})}}, []string{"body"})
	opts := DefaultOptions()
	opts.SealThresholdDocs = 1 << 30
	opts.SealPeriod = time.Hour
	opts.MergeTrigger = 1 << 30
	ix := NewIndex(schema, nil, opts)
	defer ix.Close()
	for i := 0; i < 30; i++ {
		ix.Insert(&Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": fmt.Sprintf("bad absolut item %d", i)}})
		if (i+1)%9 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()
	segs := ix.View()
	fmt.Printf("segments=%d\n", len(segs))
	fid := FieldID(0)
	for si, seg := range segs {
		for _, term := range []string{"bad", "absolut"} {
			te := seg.Lookup(fid, term)
			var docs []uint32
			if te != nil {
				it := NewPostingsIter(seg, fid, te)
				for it.Next() {
					docs = append(docs, it.Doc())
				}
			}
			fmt.Printf("seg%d term=%-8s df=%d docs=%v extids=[", si, term, te.DF(), docs)
			for _, d := range docs {
				fmt.Printf("%s ", seg.ExtID(d))
			}
			fmt.Println("]")
		}
	}
}
