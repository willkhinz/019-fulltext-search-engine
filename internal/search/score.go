package search

import "math"

type Scorer interface {
	Name() string
	Score(tf uint32, df, N uint64, dl, avgdl float64) float64
}

type BM25 struct {
	K1 float64
	B  float64
}

func (m BM25) Name() string { return "bm25" }

func (m BM25) Score(tf uint32, df, N uint64, dl, avgdl float64) float64 {
	if tf == 0 || avgdl <= 0 || N == 0 {
		return 0
	}
	idf := math.Log(1 + (float64(N)-float64(df)+0.5)/(float64(df)+0.5))
	tfF := float64(tf)
	denom := tfF + m.K1*(1-m.B+m.B*dl/avgdl)
	return idf * (tfF * (m.K1 + 1)) / denom
}

type TFIDF struct{}

func (TFIDF) Name() string { return "tfidf" }

func (TFIDF) Score(tf uint32, df, N uint64, _, _ float64) float64 {
	if tf == 0 || df == 0 || N == 0 {
		return 0
	}
	tfPart := 1 + math.Log(float64(tf))
	idf := math.Log(float64(N)/float64(df)) + 1
	if idf < 0 {
		idf = 0
	}
	return tfPart * idf
}
