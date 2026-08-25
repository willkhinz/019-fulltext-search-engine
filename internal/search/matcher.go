package search

import (
	"container/heap"
	"sort"

	"fts/internal/index"
)

type evalCtx struct {
	seg *index.Segment
}

func evaluate(n Node, ec *evalCtx) index.DocIterator {
	switch t := n.(type) {
	case *TermNode:
		fld := t.Field
		if fld == noField {
			return index.EmptyIter{}
		}
		te := ec.seg.Lookup(fld, t.Term)
		if te == nil || te.DF() == 0 {
			return index.EmptyIter{}
		}
		return index.NewPostingsIter(ec.seg, fld, te)
	case *PhraseNode:
		return newPhraseIter(t, ec)
	case *AndNode:
		return newAndIter(t.Kids, ec)
	case *OrNode:
		return newOrIter(t.Kids, ec)
	case *NotNode:
		kid := evaluate(t.Kid, ec)
		if _, isEmpty := kid.(index.EmptyIter); isEmpty {
			return index.NewAllIter(ec.seg)
		}
		return index.NewDiffIter(index.NewAllIter(ec.seg), kid)
	case *MatchAllNode:
		return index.NewAllIter(ec.seg)
	default:
		return index.EmptyIter{}
	}
}

func nodeIter(n Node, ec *evalCtx) index.DocIterator {
	return evaluate(n, ec)
}

func newAndIter(kids []Node, ec *evalCtx) index.DocIterator {
	var positive []index.DocIterator
	var negative []index.DocIterator
	for _, k := range kids {
		if nn, ok := k.(*NotNode); ok {
			it := evaluate(nn.Kid, ec)
			if _, empty := it.(index.EmptyIter); !empty {
				negative = append(negative, it)
			}
			continue
		}
		it := evaluate(k, ec)
		if _, empty := it.(index.EmptyIter); empty {
			return index.EmptyIter{}
		}
		positive = append(positive, it)
	}
	if len(positive) == 0 {
		all := index.NewAllIter(ec.seg)
		if len(negative) == 0 {
			return all
		}
		d := index.NewDiffIter(all, negative[0])
		for _, neg := range negative[1:] {
			d = index.NewDiffIter(d, neg)
		}
		return d
	}
	driver := positive[0]
	rest := positive[1:]
	return &andFilterIter{driver: driver, rest: rest, negs: negative}
}

type andFilterIter struct {
	driver index.DocIterator
	rest   []index.DocIterator
	negs   []index.DocIterator
	cur    uint32
	ok     bool
}

func (a *andFilterIter) matchAt(doc uint32) bool {
	for _, it := range a.rest {
		if !it.Advance(doc) || it.Doc() != doc {
			return false
		}
	}
	for _, it := range a.negs {
		if it.Advance(doc) && it.Doc() == doc {
			return false
		}
	}
	return true
}

func (a *andFilterIter) Next() bool {
	for a.driver.Next() {
		doc := a.driver.Doc()
		if a.matchAt(doc) {
			a.cur = doc
			a.ok = true
			return true
		}
	}
	a.ok = false
	return false
}

func (a *andFilterIter) Doc() uint32 { return a.cur }
func (a *andFilterIter) TF() uint32  { return 0 }
func (a *andFilterIter) Advance(target uint32) bool {
	if a.ok && a.cur >= target {
		return true
	}
	a.ok = false
	if !a.driver.Advance(target) {
		return false
	}
	for {
		doc := a.driver.Doc()
		if a.matchAt(doc) {
			a.cur = doc
			a.ok = true
			return true
		}
		if !a.driver.Next() {
			return false
		}
	}
}
func (a *andFilterIter) Positions() []uint32 { return nil }

type orHeap []*iterWrap

type iterWrap struct {
	it index.DocIterator
}

func (h orHeap) Len() int            { return len(h) }
func (h orHeap) Less(i, j int) bool  { return h[i].it.Doc() < h[j].it.Doc() }
func (h orHeap) Swap(i, j int)       { h[i], h[j] = h[j], h[i] }
func (h *orHeap) Push(x interface{}) { *h = append(*h, x.(*iterWrap)) }
func (h *orHeap) Pop() interface{} {
	old := *h
	n := len(old)
	x := old[n-1]
	*h = old[:n-1]
	return x
}

func newOrIter(kids []Node, ec *evalCtx) index.DocIterator {
	h := &orHeap{}
	for _, k := range kids {
		it := evaluate(k, ec)
		if _, empty := it.(index.EmptyIter); empty {
			continue
		}
		if it.Next() {
			*h = append(*h, &iterWrap{it: it})
		}
	}
	if h.Len() == 0 {
		return index.EmptyIter{}
	}
	heap.Init(h)
	return &orMerge{h: h}
}

type orMerge struct {
	h       *orHeap
	cur     uint32
	started bool
}

func (o *orMerge) Next() bool {
	for o.h.Len() > 0 {
		top := (*o.h)[0]
		d := top.it.Doc()
		if o.started && d <= o.cur {
			if !top.it.Next() {
				heap.Pop(o.h)
			} else {
				heap.Fix(o.h, 0)
			}
			continue
		}
		o.cur = d
		o.started = true
		return true
	}
	return false
}

func (o *orMerge) Doc() uint32 { return o.cur }
func (o *orMerge) TF() uint32  { return 0 }
func (o *orMerge) Advance(target uint32) bool {
	alive := (*o.h)[:0]
	for _, t := range *o.h {
		if t.it.Doc() >= target || t.it.Advance(target) {
			alive = append(alive, t)
		}
	}
	*o.h = alive
	if o.h.Len() == 0 {
		return false
	}
	heap.Init(o.h)
	if o.started && o.cur >= target {
		return true
	}
	o.cur = (*o.h)[0].it.Doc()
	o.started = true
	return true
}

func (o *orMerge) Positions() []uint32 { return nil }

type phraseIter struct {
	pn        *PhraseNode
	ec        *evalCtx
	docs      []index.DocIterator
	started   bool
	exhausted bool
	cur       uint32
	ok        bool
}

func newPhraseIter(pn *PhraseNode, ec *evalCtx) index.DocIterator {
	fld := pn.Field
	if fld == noField {
		return index.EmptyIter{}
	}
	docs := make([]index.DocIterator, 0, len(pn.Terms))
	for _, t := range pn.Terms {
		te := ec.seg.Lookup(fld, t)
		if te == nil || te.DF() == 0 {
			return index.EmptyIter{}
		}
		docs = append(docs, index.NewPostingsIter(ec.seg, fld, te))
	}
	return &phraseIter{pn: pn, ec: ec, docs: docs}
}

func (p *phraseIter) Next() bool {
	if p.exhausted {
		return false
	}
	p.started = true
	for _, it := range p.docs {
		if !it.Next() {
			p.exhausted = true
			return false
		}
	}
	return p.alignAndVerify()
}

func (p *phraseIter) alignAndVerify() bool {
	for {
		maxDoc := p.docs[0].Doc()
		for _, it := range p.docs[1:] {
			if it.Doc() > maxDoc {
				maxDoc = it.Doc()
			}
		}
		alignOK := true
		for _, it := range p.docs {
			if !it.Advance(maxDoc) {
				alignOK = false
				break
			}
		}
		if !alignOK {
			p.exhausted = true
			return false
		}
		allEqual := true
		for _, it := range p.docs {
			if it.Doc() != maxDoc {
				allEqual = false
				break
			}
		}
		if !allEqual {
			continue
		}
		if p.verifyPositions() {
			p.cur = maxDoc
			return true
		}
		for _, it := range p.docs {
			if !it.Next() {
				p.exhausted = true
				return false
			}
		}
	}
}

func (p *phraseIter) verifyPositions() bool {
	posLists := make([][]uint32, len(p.docs))
	for i, it := range p.docs {
		ps := it.Positions()
		if len(ps) == 0 {
			return false
		}
		posLists[i] = ps
	}
	if p.pn.Slop <= 0 {
		return hasExactSequence(posLists)
	}
	return minSpanWithin(posLists, p.pn.Slop)
}

func (p *phraseIter) Doc() uint32 { return p.cur }
func (p *phraseIter) TF() uint32  { return 1 }
func (p *phraseIter) Advance(target uint32) bool {
	if p.exhausted {
		return false
	}
	if p.started && p.cur >= target {
		return true
	}
	p.started = true
	for _, it := range p.docs {
		if !it.Advance(target) {
			p.exhausted = true
			return false
		}
	}
	return p.alignAndVerify()
}
func (p *phraseIter) Positions() []uint32 { return nil }

func hasExactSequence(lists [][]uint32) bool {
	first := lists[0]
	for _, start := range first {
		match := true
		for off := 1; off < len(lists); off++ {
			want := start + uint32(off)
			list := lists[off]
			lo, hi := 0, len(list)
			found := false
			for lo < hi {
				mid := (lo + hi) / 2
				if list[mid] == want {
					found = true
					break
				} else if list[mid] < want {
					lo = mid + 1
				} else {
					hi = mid
				}
			}
			if !found {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func minSpanWithin(lists [][]uint32, slop int) bool {
	type ev struct {
		pos  uint32
		term int
	}
	total := 0
	for _, l := range lists {
		total += len(l)
	}
	events := make([]ev, 0, total)
	for ti, l := range lists {
		for _, pos := range l {
			events = append(events, ev{pos: pos, term: ti})
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].pos != events[j].pos {
			return events[i].pos < events[j].pos
		}
		return events[i].term < events[j].term
	})
	k := len(lists)
	count := make([]int, k)
	covered := 0
	best := int64(1<<62 - 1)
	left := 0
	for right := 0; right < len(events); right++ {
		t := events[right].term
		count[t]++
		if count[t] == 1 {
			covered++
		}
		for covered == k {
			span := int64(events[right].pos) - int64(events[left].pos)
			if span < best {
				best = span
			}
			lt := events[left].term
			count[lt]--
			if count[lt] == 0 {
				covered--
			}
			left++
		}
		if best <= int64(slop) {
			return true
		}
	}
	return false
}

func ExpandDefaultsForProbe(n Node, schema *index.Schema) Node { return expandDefaults(n, schema) }

type EvalCtxForProbe struct{ Seg *index.Segment }

func EvaluateForProbe(n Node, ec *EvalCtxForProbe) index.DocIterator {
	return evaluate(n, &evalCtx{seg: ec.Seg})
}
