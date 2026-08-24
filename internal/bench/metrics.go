package bench

import (
	"math"
	"sort"
)

func dcgAtK(gains []float64, k int) float64 {
	if k > len(gains) {
		k = len(gains)
	}
	sum := 0.0
	for i := 0; i < k; i++ {
		sum += gains[i] / math.Log2(float64(i+2))
	}
	return sum
}

func NDCG(rankedGains []float64, allJudgedGains []float64, k int) float64 {
	if len(allJudgedGains) == 0 {
		return 0
	}
	ideal := make([]float64, len(allJudgedGains))
	copy(ideal, allJudgedGains)
	sort.Slice(ideal, func(i, j int) bool { return ideal[i] > ideal[j] })
	idcg := dcgAtK(ideal, k)
	if idcg <= 0 {
		return 0
	}
	return dcgAtK(rankedGains, k) / idcg
}

func AP(rankedBinary []bool, numRelevant int) float64 {
	if numRelevant == 0 {
		return 0
	}
	hits := 0
	sum := 0.0
	for i, r := range rankedBinary {
		if r {
			hits++
			sum += float64(hits) / float64(i+1)
		}
	}
	return sum / float64(numRelevant)
}

func PrecisionAtK(rankedBinary []bool, k int) float64 {
	n := k
	if n > len(rankedBinary) {
		n = len(rankedBinary)
	}
	if n == 0 {
		return 0
	}
	hits := 0
	for i := 0; i < n; i++ {
		if rankedBinary[i] {
			hits++
		}
	}
	return float64(hits) / float64(n)
}

type MeanTracker struct {
	Sum   float64
	Count int
}

func (m *MeanTracker) Add(v float64) {
	m.Sum += v
	m.Count++
}

func (m *MeanTracker) Mean() float64 {
	if m.Count == 0 {
		return 0
	}
	return m.Sum / float64(m.Count)
}

type Latencies struct{ V []int64 }

func (l *Latencies) Add(ns int64) { l.V = append(l.V, ns) }

func (l *Latencies) Percentile(p float64) int64 {
	if len(l.V) == 0 {
		return 0
	}
	sorted := make([]int64, len(l.V))
	copy(sorted, l.V)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	idx := int(math.Ceil(p/100*float64(len(sorted)))) - 1
	if idx < 0 {
		idx = 0
	}
	if idx >= len(sorted) {
		idx = len(sorted) - 1
	}
	return sorted[idx]
}

func (l *Latencies) Mean() float64 {
	if len(l.V) == 0 {
		return 0
	}
	var s int64
	for _, v := range l.V {
		s += v
	}
	return float64(s) / float64(len(l.V))
}

func (l *Latencies) Max() int64 {
	var mx int64
	for _, v := range l.V {
		if v > mx {
			mx = v
		}
	}
	return mx
}

func (l *Latencies) Count() int { return len(l.V) }
