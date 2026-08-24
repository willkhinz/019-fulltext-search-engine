package index

import (
	"fts/internal/compress"
)

func encodeBlock(e *compress.Encoder, prev uint32, posts []postingRaw) (newPrev uint32) {
	e.Reset()
	for i := range posts {
		e.WriteDeltaSorted(prev, []uint32{posts[i].doc})
		prev = posts[i].doc
	}
	newPrev = prev
	for i := range posts {
		e.WriteUint(posts[i].tf)
	}
	for i := range posts {
		ps := posts[i].pos
		if len(ps) == 0 {
			continue
		}
		prevP := ps[0]
		e.WriteUint(prevP)
		for j := 1; j < len(ps); j++ {
			d := ps[j] - prevP
			prevP = ps[j]
			e.WriteUint(d)
		}
	}
	return
}

func decodeDocs(arena []byte, h BlockHdr, base uint32) []uint32 {
	out := make([]uint32, h.nDocs)
	region := arena[h.off : h.off+h.docLen]
	pos := 0
	cur := base
	for i := range out {
		d, np := compress.GetVarint(region, pos)
		pos = np
		cur += d
		out[i] = cur
	}
	return out
}

func decodeTFs(arena []byte, h BlockHdr) []uint32 {
	out := make([]uint32, h.nDocs)
	region := arena[h.off+h.docLen : h.off+h.docLen+h.tfLen]
	pos := 0
	for i := range out {
		v, np := compress.GetVarint(region, pos)
		pos = np
		out[i] = v
	}
	return out
}

func decodePositions(arena []byte, h BlockHdr, tfs []uint32) [][]uint32 {
	out := make([][]uint32, h.nDocs)
	region := arena[h.off+h.docLen+h.tfLen : h.off+h.docLen+h.tfLen+h.posLen]
	pos := 0
	for i, tf := range tfs {
		ps := make([]uint32, tf)
		if tf > 0 {
			p, np := compress.GetVarint(region, pos)
			pos = np
			ps[0] = p
			for j := 1; j < int(tf); j++ {
				d, np2 := compress.GetVarint(region, pos)
				pos = np2
				ps[j] = ps[j-1] + d
			}
		}
		out[i] = ps
	}
	return out
}

func rawBytesEstimate(posts []postingRaw) int64 {
	var n int64
	for _, p := range posts {
		n += 4 + 4 + int64(len(p.pos))*4
	}
	return n
}
