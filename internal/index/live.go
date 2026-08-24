package index

import (
	"sync"
)

type liveList struct {
	docs []uint32
	tfs  []uint32
	pos  [][]uint32
}

type liveBuffer struct {
	mu         sync.Mutex
	nextDoc    uint32
	fieldLens  [][]uint32
	extIDs     []string
	extIndex   map[string]uint32
	pendingDel map[string]bool
	terms      []map[string]*liveList
	facets     []FacetBuilder
	bytesEst   int64
}

type FacetBuilder struct {
	vals   []uint32
	starts []uint32
}

func (fb *FacetBuilder) markDoc() {
	fb.starts = append(fb.starts, uint32(len(fb.vals)))
}

func (fb *FacetBuilder) push(ids []uint32) {
	fb.vals = append(fb.vals, ids...)
}

func (fb *FacetBuilder) docRange(i int, total int) ([]uint32, bool) {
	if i >= len(fb.starts) {
		return nil, false
	}
	lo := fb.starts[i]
	var hi uint32
	if i+1 < len(fb.starts) {
		hi = fb.starts[i+1]
	} else {
		hi = uint32(len(fb.vals))
	}
	return fb.vals[lo:hi], true
}

func newLiveBuffer(schema *Schema, numFacets int) *liveBuffer {
	lb := &liveBuffer{
		extIndex:   make(map[string]uint32, 1024),
		pendingDel: make(map[string]bool),
		terms:      make([]map[string]*liveList, schema.NumFields()),
		fieldLens:  make([][]uint32, schema.NumFields()),
		facets:     make([]FacetBuilder, numFacets),
	}
	for f := range lb.terms {
		lb.terms[f] = make(map[string]*liveList, 4096)
	}
	return lb
}

func (lb *liveBuffer) append(d *Document, schema *Schema, facetDict *FacetDictionary) {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	if _, dup := lb.extIndex[d.ExtID]; dup {
		return
	}
	doc := lb.nextDoc
	lb.nextDoc++
	lb.extIDs = append(lb.extIDs, d.ExtID)
	lb.extIndex[d.ExtID] = doc
	for f := range lb.fieldLens {
		lb.fieldLens[f] = append(lb.fieldLens[f], 0)
	}
	for fi := range lb.facets {
		lb.facets[fi].markDoc()
	}
	for name, text := range d.Fields {
		fid, ok := schema.Field(name)
		if !ok {
			continue
		}
		toks := schema.Fields[fid].Analyzer.Analyze(text)
		lb.fieldLens[fid][doc] = uint32(len(toks))
		lb.bytesEst += int64(len(text))
		counts := make(map[string]int, len(toks))
		firstPos := make(map[string][]uint32, len(toks))
		for _, tk := range toks {
			counts[tk.Term]++
			firstPos[tk.Term] = append(firstPos[tk.Term], uint32(tk.Pos))
		}
		for term, tf := range counts {
			ll := lb.terms[fid][term]
			if ll == nil {
				ll = &liveList{}
				lb.terms[fid][term] = ll
			}
			ll.docs = append(ll.docs, doc)
			ll.tfs = append(ll.tfs, uint32(tf))
			ll.pos = append(ll.pos, firstPos[term])
		}
	}
	for fname, vals := range d.Facets {
		fi := facetDict.IndexOf(fname)
		if fi < 0 {
			continue
		}
		ids := facetDict.Intern(fname, fi, vals)
		lb.facets[fi].push(ids)
	}
}

func (lb *liveBuffer) markDeleted(extID string) bool {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	if _, ok := lb.extIndex[extID]; ok {
		delete(lb.extIndex, extID)
		lb.pendingDel[extID] = true
		return true
	}
	return false
}

func (lb *liveBuffer) seal(schema *Schema) *Segment {
	lb.mu.Lock()
	defer lb.mu.Unlock()

	keep := make([]bool, lb.nextDoc)
	nKeep := 0
	for i, ext := range lb.extIDs {
		if lb.pendingDel[ext] || ext == "" {
			continue
		}
		keep[i] = true
		nKeep++
	}
	if nKeep == 0 {
		return nil
	}

	segs := &Segment{schema: schema}
	segs.numDocs = uint32(nKeep)
	segs.fields = make([]map[string]*TermEntry, len(lb.terms))
	segs.fieldLens = make([][]uint32, len(lb.fieldLens))
	segs.facets = make([]*FacetData, len(lb.facets))

	enc := newSealEncoder()

	oldToNew := make([]uint32, lb.nextDoc)
	for i := range oldToNew {
		oldToNew[i] = ^uint32(0)
	}
	newID := uint32(0)
	for i := range keep {
		if keep[i] {
			oldToNew[i] = newID
			newID++
		}
	}

	segs.extOffs = make([]int32, 0, nKeep+1)
	var off int32
	segs.extOffs = append(segs.extOffs, 0)
	for i := range keep {
		if !keep[i] {
			continue
		}
		ext := lb.extIDs[i]
		segs.extArena = append(segs.extArena, ext...)
		off += int32(len(ext))
		segs.extOffs = append(segs.extOffs, off)
	}

	for f := range lb.terms {
		segs.fields[f] = make(map[string]*TermEntry, len(lb.terms[f]))
		srcLens := lb.fieldLens[f]
		dst := make([]uint32, 0, nKeep)
		for i := range keep {
			if keep[i] {
				dst = append(dst, srcLens[i])
			}
		}
		segs.fieldLens[f] = dst
	}

	type outTerm struct {
		te    *TermEntry
		posts []postingRaw
	}
	for f := range lb.terms {
		out := make(map[string]*outTerm, len(lb.terms[f]))
		for term, ll := range lb.terms[f] {
			ot := &outTerm{}
			for k := range ll.docs {
				srcDoc := ll.docs[k]
				if !keep[srcDoc] {
					continue
				}
				nd := oldToNew[srcDoc]
				ot.posts = append(ot.posts, postingRaw{doc: nd, tf: ll.tfs[k], pos: ll.pos[k]})
			}
			if len(ot.posts) > 0 {
				ot.te = &TermEntry{df: uint32(len(ot.posts))}
				out[term] = ot
			}
		}
		for term, ot := range out {
			segs.writeTerm(enc, FieldID(f), term, ot.posts)
		}
	}

	for fi := range lb.facets {
		fd := &FacetData{offs: make([]uint32, 0, nKeep+1), vals: make([]uint32, 0)}
		fd.offs = append(fd.offs, 0)
		src := &lb.facets[fi]
		for i := range keep {
			if !keep[i] {
				continue
			}
			vals, ok := src.docRange(i, int(lb.nextDoc))
			if ok {
				fd.vals = append(fd.vals, vals...)
			}
			fd.offs = append(fd.offs, uint32(len(fd.vals)))
		}
		segs.facets[fi] = fd
	}

	segs.initStats()
	return segs
}
