package search

import (
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"fts/internal/analysis"
	"fts/internal/index"
)

func TestPhraseFuzzMultiBlock(t *testing.T) {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	schema := index.NewSchema([]index.FieldSpec{{Name: "body", Weight: 1.0, Analyzer: stem}}, []string{"body"})
	vocab := []string{"alpha", "bravo", "charlie", "delta", "echo"}
	for seed := int64(1); seed <= 5; seed++ {
		rng := rand.New(rand.NewSource(seed))
		opts := index.DefaultOptions()
		opts.SealThresholdDocs = 1 << 30
		opts.SealPeriod = 1 << 40
		opts.MergeTrigger = 1 << 30
		ix := index.NewIndex(schema, nil, opts)
		n := 800
		texts := make([]string, n)
		for i := 0; i < n; i++ {
			words := make([]string, 6+rng.Intn(10))
			for w := range words {
				words[w] = vocab[rng.Intn(len(vocab))]
			}
			texts[i] = strings.Join(words, " ")
			ix.Insert(&index.Document{ExtID: fmt.Sprintf("d%d", i), Fields: map[string]string{"body": texts[i]}})
			if (i+1)%9 == 0 {
				ix.Flush()
			}
		}
		ix.Flush()
		for ix.Stats().LiveDocs > 0 {
		}

		stemmedVocab := map[string]string{}
		for _, w := range vocab {
			stemmedVocab[w] = stem.Analyze(w)[0].Term
		}
		for _, phrase := range [][2]string{{"alpha", "bravo"}, {"bravo", "charlie"}, {"delta", "echo"}, {"echo", "alpha"}} {
			for slop := 0; slop <= 2; slop++ {
				q := fmt.Sprintf(`"%s %s"`, phrase[0], phrase[1])
				if slop > 0 {
					q += fmt.Sprintf("~%d", slop)
				}
				t1 := stemmedVocab[phrase[0]]
				t2 := stemmedVocab[phrase[1]]
				res, err := Search(ix, SearchRequest{Query: q, TopK: n})
				if err != nil {
					t.Fatal(err)
				}
				engine := map[string]bool{}
				for _, h := range res.Hits {
					engine[h.ExtID] = true
				}
				want := map[string]bool{}
				for i, txt := range texts {
					toks := stem.Analyze(txt)
					pos := map[string][]uint32{}
					for _, tk := range toks {
						pos[tk.Term] = append(pos[tk.Term], uint32(tk.Pos))
					}
					l1 := pos[t1]
					l2 := pos[t2]
					if len(l1) == 0 || len(l2) == 0 {
						continue
					}
					match := false
					for _, p1 := range l1 {
						for _, p2 := range l2 {
							span := int64(p2) - int64(p1)
							if span < 0 {
								span = -span
							}
							if slop == 0 {
								if int64(p2) == int64(p1)+1 {
									match = true
								}
							} else if span <= int64(slop) {
								match = true
							}
						}
					}
					if match {
						want[fmt.Sprintf("d%d", i)] = true
					}
				}
				if len(engine) != len(want) {
					extraN, missN := 0, 0
					for id := range engine {
						if !want[id] {
							extraN++
							if extraN <= 3 {
								var dn int
								fmt.Sscanf(id, "d%d", &dn)
								t.Logf("EXTRA %s text=%q", id, texts[dn])
							}
						}
					}
					for id := range want {
						if !engine[id] {
							missN++
							if missN <= 3 {
								var dn int
								fmt.Sscanf(id, "d%d", &dn)
								t.Logf("MISS %s text=%q", id, texts[dn])
							}
						}
					}
					t.Fatalf("seed=%d q=%q engine=%d want=%d extra=%d miss=%d", seed, q, len(engine), len(want), extraN, missN)
				}
				for id := range engine {
					if !want[id] {
						t.Fatalf("seed=%d q=%q extra %s", seed, q, id)
					}
				}
			}
		}
		ix.Close()
	}
	t.Log("phrase fuzz clean")
}
