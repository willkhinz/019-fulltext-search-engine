package index

import (
	"fmt"
	"testing"
	"time"

	"fts/internal/analysis"
)

func TestPositionsIntegrityMultiBlock(t *testing.T) {
	schema := NewSchema([]FieldSpec{
		{Name: "body", Weight: 1.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})},
	}, []string{"body"})
	opts := DefaultOptions()
	opts.SealThresholdDocs = 100000
	opts.SealPeriod = time.Hour
	ix := NewIndex(schema, nil, opts)
	defer ix.Close()

	type expPos struct {
		term string
		pos  uint32
	}
	source := make([][]expPos, 600)
	for i := 0; i < 600; i++ {
		var body string
		for w := 0; w < 40; w++ {
			body += fmt.Sprintf("w%d ", (i+w)%3)
		}
		ix.Insert(&Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": body}})
		toks := schema.Fields[0].Analyzer.Analyze(body)
		for _, tk := range toks {
			source[i] = append(source[i], expPos{tk.Term, uint32(tk.Pos)})
		}
	}
	ix.Flush()
	segs := ix.View()
	if len(segs) != 1 {
		t.Fatalf("segs=%d", len(segs))
	}
	seg := segs[0]
	fid := FieldID(0)
	bad := 0
	checkedTerms := 0
	extOf := make([]string, seg.RawNumDocs())
	for d := uint32(0); d < seg.RawNumDocs(); d++ {
		extOf[d] = seg.ExtID(d)
	}
	numOf := map[string]int{}
	for i := range source {
		numOf[fmt.Sprintf("d%d", i)] = i
	}
	for term, te := range seg.Terms(fid) {
		it := NewPostingsIter(seg, fid, te)
		checkedTerms++
		for it.Next() {
			n, ok := numOf[extOf[it.Doc()]]
			if !ok {
				t.Fatalf("unknown ext %s", extOf[it.Doc()])
			}
			want := map[uint32]bool{}
			for _, ep := range source[n] {
				if ep.term == term {
					want[ep.pos] = true
				}
			}
			got := it.Positions()
			if len(got) != len(want) {
				bad++
				if bad < 5 {
					t.Errorf("term=%s doc=%d got %v want %v", term, n, got, want)
				}
				continue
			}
			for _, g := range got {
				if !want[g] {
					bad++
					if bad < 5 {
						t.Errorf("term=%s doc=%d unexpected pos %d", term, n, g)
					}
					break
				}
			}
		}
	}
	t.Logf("terms=%d bad=%d", checkedTerms, bad)
	if bad > 0 {
		t.Fatal("position integrity violated")
	}
}
