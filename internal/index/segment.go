package index

import (
	"fts/internal/compress"
	"sync/atomic"
)

type Segment struct {
	schema           *Schema
	numDocs          uint32
	fields           []map[string]*TermEntry
	arena            []byte
	fieldLens        [][]uint32
	extArena         []byte
	extOffs          []int32
	facets           []*FacetData
	tombs            Tombstones
	deleted          atomic.Int32
	sumLiveLens      []atomic.Int64
	bytesPostings    int64
	bytesRawEstimate int64
}

func (s *Segment) initStats() {
	nf := len(s.fieldLens)
	s.sumLiveLens = make([]atomic.Int64, nf)
	for f := 0; f < nf; f++ {
		var sum int64
		for _, v := range s.fieldLens[f] {
			sum += int64(v)
		}
		s.sumLiveLens[f].Store(sum)
	}
}

type sealEncoder struct {
	e *compress.Encoder
}

func newSealEncoder() *sealEncoder {
	return &sealEncoder{e: compress.NewEncoder(1 << 16)}
}

func (s *Segment) writeTerm(enc *sealEncoder, f FieldID, term string, posts []postingRaw) {
	if len(posts) == 0 {
		return
	}
	te := s.fields[f][term]
	if te == nil {
		te = &TermEntry{}
		s.fields[f][term] = te
	}
	prev := uint32(0)
	for start := 0; start < len(posts); start += blockSize {
		end := start + blockSize
		if end > len(posts) {
			end = len(posts)
		}
		chunk := posts[start:end]
		newPrev := encodeBlock(enc.e, prev, chunk)
		b := enc.e.Bytes()
		hdr := BlockHdr{
			lastDoc: chunk[len(chunk)-1].doc,
			nDocs:   uint16(len(chunk)),
			off:     int32(len(s.arena)),
		}
		s.arena = append(s.arena, b...)
		docsEnd := 0
		p := 0
		for range chunk {
			_, p = compress.GetVarint(b, p)
		}
		docsEnd = p
		q := docsEnd
		for range chunk {
			_, q = compress.GetVarint(b, q)
		}
		hdr.docLen = int32(docsEnd)
		hdr.tfLen = int32(q - docsEnd)
		hdr.posLen = int32(len(b)) - int32(q)
		te.blocks = append(te.blocks, hdr)
		s.bytesPostings += int64(len(b))
		prev = newPrev
	}
	te.df = uint32(len(posts))
	s.bytesRawEstimate += rawBytesEstimate(posts)
}

func (s *Segment) NumDocs() uint32      { return s.numDocs - uint32(s.deleted.Load()) }
func (s *Segment) RawNumDocs() uint32   { return s.numDocs }
func (s *Segment) DeletedCount() uint32 { return uint32(s.deleted.Load()) }

func (s *Segment) Lookup(f FieldID, term string) *TermEntry {
	return s.fields[f][term]
}

func (s *Segment) IsDeleted(doc uint32) bool { return s.tombs.Has(doc) }

func (s *Segment) tombstone(doc uint32) bool {
	if s.tombs.Has(doc) {
		return false
	}
	s.tombs.Add(doc)
	s.deleted.Add(1)
	if s.sumLiveLens != nil {
		for f := range s.sumLiveLens {
			s.sumLiveLens[f].Add(-int64(s.fieldLens[f][doc]))
		}
	}
	return true
}

func (s *Segment) FieldLen(f FieldID, doc uint32) uint32 { return s.fieldLens[f][doc] }

func (s *Segment) SumFieldLen(f FieldID) uint64 {
	if s.sumLiveLens != nil {
		v := s.sumLiveLens[f].Load()
		if v < 0 {
			return 0
		}
		return uint64(v)
	}
	var sum uint64
	for _, x := range s.fieldLens[f] {
		sum += uint64(x)
	}
	return sum
}

func (s *Segment) ExtID(doc uint32) string {
	lo := s.extOffs[doc]
	hi := s.extOffs[doc+1]
	return string(s.extArena[lo:hi])
}

func (s *Segment) Facets(fi int) *FacetData {
	if fi < len(s.facets) {
		return s.facets[fi]
	}
	return nil
}

func (s *Segment) BytesPostings() int64    { return s.bytesPostings }
func (s *Segment) BytesRawEstimate() int64 { return s.bytesRawEstimate }

func (te *TermEntry) DF() uint32 { return te.df }

func (s *Segment) Terms(f FieldID) map[string]*TermEntry {
	return s.fields[f]
}
