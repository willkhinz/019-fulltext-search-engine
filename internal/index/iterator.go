package index

type DocIterator interface {
	Next() bool
	Doc() uint32
	TF() uint32
	Advance(target uint32) bool
	Positions() []uint32
}

type PostingsIter struct {
	seg      *Segment
	ent      *TermEntry
	bi       int
	docs     []uint32
	tfs      []uint32
	posCache [][]uint32
	pi       int
	base     uint32
	valid    bool
}

func NewPostingsIter(seg *Segment, f FieldID, te *TermEntry) *PostingsIter {
	return &PostingsIter{seg: seg, ent: te, pi: -1, bi: -1}
}

func (it *PostingsIter) loadBlock(bi int) {
	h := it.ent.blocks[bi]
	it.docs = decodeDocs(it.seg.arena, h, it.base)
	it.tfs = decodeTFs(it.seg.arena, h)
	it.posCache = nil
	it.base = h.lastDoc
	it.bi = bi
}

func (it *PostingsIter) ensurePos() {
	if it.posCache == nil {
		it.posCache = decodePositions(it.seg.arena, it.ent.blocks[it.bi], it.tfs)
	}
}

func (it *PostingsIter) Next() bool {
	if !it.valid && it.bi >= 0 {
		return false
	}
	if it.pi+1 < len(it.docs) {
		it.pi++
		it.valid = true
		return true
	}
	if it.bi+1 >= len(it.ent.blocks) {
		it.valid = false
		return false
	}
	it.loadBlock(it.bi + 1)
	it.pi = 0
	it.valid = true
	return true
}

func (it *PostingsIter) Doc() uint32 { return it.docs[it.pi] }
func (it *PostingsIter) TF() uint32  { return it.tfs[it.pi] }

func (it *PostingsIter) Positions() []uint32 {
	if it.pi < 0 || it.pi >= len(it.docs) {
		return nil
	}
	it.ensurePos()
	return it.posCache[it.pi]
}

func (it *PostingsIter) Advance(target uint32) bool {
	if it.valid && it.pi >= 0 && it.docs[it.pi] >= target {
		return true
	}
	blocks := it.ent.blocks
	nb := -1
	if it.bi >= 0 && it.bi < len(blocks) && blocks[it.bi].lastDoc >= target {
		nb = it.bi
	} else {
		lo := it.bi + 1
		hi := len(blocks) - 1
		for lo <= hi {
			mid := (lo + hi) / 2
			if blocks[mid].lastDoc >= target {
				nb = mid
				hi = mid - 1
			} else {
				lo = mid + 1
			}
		}
	}
	if nb < 0 {
		it.valid = false
		return false
	}
	if nb != it.bi {
		if nb > 0 {
			it.base = blocks[nb-1].lastDoc
		} else {
			it.base = 0
		}
		it.loadBlock(nb)
		it.pi = -1
	}
	for i := it.pi + 1; i < len(it.docs); i++ {
		if it.docs[i] >= target {
			it.pi = i
			it.valid = true
			return true
		}
	}
	it.valid = false
	return false
}

type AllIter struct {
	seg *Segment
	cur int32
}

func NewAllIter(seg *Segment) *AllIter {
	return &AllIter{seg: seg, cur: -1}
}

func (ai *AllIter) Next() bool {
	n := int32(ai.seg.RawNumDocs())
	for ai.cur+1 < n {
		ai.cur++
		if !ai.seg.IsDeleted(uint32(ai.cur)) {
			return true
		}
	}
	return false
}

func (ai *AllIter) Doc() uint32 { return uint32(ai.cur) }
func (ai *AllIter) TF() uint32  { return 0 }
func (ai *AllIter) Advance(t uint32) bool {
	if ai.cur >= 0 && uint32(ai.cur) >= t {
		return true
	}
	ai.cur = int32(t) - 1
	return ai.Next()
}
func (ai *AllIter) Positions() []uint32 { return nil }

type DiffIter struct {
	all DocIterator
	sub DocIterator
	subOK bool
	cur   uint32
	ok    bool
}

func NewDiffIter(all, sub DocIterator) *DiffIter {
	d := &DiffIter{all: all}
	d.subOK = sub.Next()
	d.sub = sub
	return d
}

func (d *DiffIter) Next() bool {
	for d.all.Next() {
		doc := d.all.Doc()
		for d.subOK && d.sub.Doc() < doc {
			d.subOK = d.sub.Advance(doc)
		}
		if d.subOK && d.sub.Doc() == doc {
			continue
		}
		d.cur = doc
		d.ok = true
		return true
	}
	d.ok = false
	return false
}

func (d *DiffIter) Doc() uint32 { return d.cur }
func (d *DiffIter) TF() uint32  { return 0 }
func (d *DiffIter) Advance(t uint32) bool {
	if d.ok && d.cur >= t {
		return true
	}
	d.all.Advance(t)
	return d.Next()
}
func (d *DiffIter) Positions() []uint32 { return nil }

type EmptyIter struct{}

func (EmptyIter) Next() bool              { return false }
func (EmptyIter) Doc() uint32             { return 0 }
func (EmptyIter) TF() uint32              { return 0 }
func (EmptyIter) Advance(uint32) bool     { return false }
func (EmptyIter) Positions() []uint32     { return nil }
