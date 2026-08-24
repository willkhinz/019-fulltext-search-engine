package index

func (lb *liveBuffer) searchableSize() int {
	lb.mu.Lock()
	defer lb.mu.Unlock()
	return len(lb.extIDs) - len(lb.pendingDel)
}

func MergeSegments(victims []*Segment, schema *Schema) (*Segment, [][]uint32) {
	totalSurvivors := 0
	survivors := make([][]uint32, len(victims))
	for vi, v := range victims {
		var surv []uint32
		for d := uint32(0); d < v.RawNumDocs(); d++ {
			if !v.IsDeleted(d) {
				surv = append(surv, d)
			}
		}
		if len(surv) == 0 {
			survivors[vi] = nil
			continue
		}
		survivors[vi] = surv
		totalSurvivors += len(surv)
	}
	if totalSurvivors == 0 {
		return nil, survivors
	}

	nf := schema.NumFields()
	out := &Segment{
		schema:    schema,
		numDocs:   uint32(totalSurvivors),
		fields:    make([]map[string]*TermEntry, nf),
		fieldLens: make([][]uint32, nf),
		facets:    make([]*FacetData, len(victims[0].facets)),
	}

	base := uint32(0)
	bases := make([]uint32, len(victims))
	docRemap := make([][]uint32, len(victims))
	for vi, v := range victims {
		bases[vi] = base
		rm := make([]uint32, v.RawNumDocs())
		for li, srcDoc := range survivors[vi] {
			rm[srcDoc] = base + uint32(li)
			out.extArena = append(out.extArena, v.extArena[v.extOffs[srcDoc]:v.extOffs[srcDoc+1]]...)
			out.extOffs = append(out.extOffs, int32(len(out.extArena)))
		}
		docRemap[vi] = rm
		base += uint32(len(survivors[vi]))
	}
	out.extOffs = append([]int32{0}, out.extOffs...)

	for f := 0; f < nf; f++ {
		lens := make([]uint32, 0, totalSurvivors)
		for vi, v := range victims {
			for _, srcDoc := range survivors[vi] {
				lens = append(lens, v.fieldLens[f][srcDoc])
			}
		}
		out.fieldLens[f] = lens
	}

	for fi := range out.facets {
		fd := &FacetData{offs: make([]uint32, 1, totalSurvivors+1)}
		fd.offs[0] = 0
		for vi, v := range victims {
			srcFD := v.facets[fi]
			if srcFD == nil {
				continue
			}
			for _, srcDoc := range survivors[vi] {
				lo, hi := srcFD.offs[srcDoc], srcFD.offs[srcDoc+1]
				fd.vals = append(fd.vals, srcFD.vals[lo:hi]...)
				fd.offs = append(fd.offs, uint32(len(fd.vals)))
			}
		}
		out.facets[fi] = fd
	}

	type acc struct {
		te    *TermEntry
		posts []postingRaw
	}
	enc := newSealEncoder()
	for f := 0; f < nf; f++ {
		fid := FieldID(f)
		union := make(map[string]*acc, 1024)
		for vi, v := range victims {
			for term, te := range v.fields[fid] {
				a := union[term]
				if a == nil {
					a = &acc{}
					union[term] = a
				}
				it := NewPostingsIter(v, fid, te)
				rm := docRemap[vi]
				for it.Next() {
					d := it.Doc()
					nd := rm[d]
					a.posts = append(a.posts, postingRaw{doc: nd, tf: it.TF(), pos: it.Positions()})
				}
			}
		}
		out.fields[fid] = make(map[string]*TermEntry, len(union))
		for term, a := range union {
			out.writeTerm(enc, fid, term, a.posts)
		}
	}

	out.initStats()
	return out, survivors
}
