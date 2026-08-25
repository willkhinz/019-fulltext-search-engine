package index

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"
	"time"

	"fts/internal/analysis"
)

func TestDumpFuzzSegment(t *testing.T) {
	schema := NewSchema([]FieldSpec{{Name: "body", Weight: 1.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})}}, []string{"body"})
	vocab := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	rng := rand.New(rand.NewSource(1))
	opts := DefaultOptions()
	opts.SealThresholdDocs = 1 << 30
	opts.SealPeriod = time.Hour
	opts.MergeTrigger = 1 << 30
	ix := NewIndex(schema, nil, opts)
	defer ix.Close()
	n := 800
	texts := make([]string, n)
	for i := 0; i < n; i++ {
		words := make([]string, 6+rng.Intn(10))
		for w := range words {
			words[w] = vocab[rng.Intn(len(vocab))]
		}
		texts[i] = strings.Join(words, " ")
		ix.Insert(&Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": texts[i]}})
		if (i+1)%9 == 0 {
			ix.Flush()
		}
	}
	ix.Flush()

	segs := ix.View()
	fid := FieldID(0)
	for si, seg := range segs {
		for d := uint32(0); d < seg.RawNumDocs(); d++ {
			if seg.ExtID(d) == "d632" {
				localID := d
				fmt.Printf("d632 in seg %d local %d text=%q\n", si, localID, texts[632])
				for _, term := range []string{"alpha", "bravo"} {
					te := seg.Lookup(fid, term)
					if te == nil {
						fmt.Printf("  seg%d term %s MISSING\n", si, term)
						continue
					}
					it := NewPostingsIter(seg, fid, te)
					found := false
					cnt := 0
					for it.Next() {
						cnt++
						if it.Doc() == localID {
							found = true
							fmt.Printf("  seg%d term=%s HAS d632 pos=%v\n", si, term, it.Positions())
						}
					}
					fmt.Printf("  seg%d term=%s df=%d iterated=%d found=%v\n", si, term, te.DF(), cnt, found)
				}
			}
		}
	}
}
