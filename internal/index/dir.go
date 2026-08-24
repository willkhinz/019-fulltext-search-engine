package index

import (
	"sync"
	"sync/atomic"
	"time"
)

type Options struct {
	SealThresholdDocs int
	SealPeriod        time.Duration
	MergeTrigger      int
	MergeMaxFanIn     int
}

func DefaultOptions() Options {
	return Options{
		SealThresholdDocs: 32768,
		SealPeriod:        200 * time.Millisecond,
		MergeTrigger:      8,
		MergeMaxFanIn:     6,
	}
}

type Index struct {
	Schema *Schema
	Facets *FacetDictionary
	opts   Options

	mu       sync.RWMutex
	segments []*Segment
	live     *liveBuffer

	idMu sync.RWMutex
	idMap map[string]docLoc

	delMu sync.Mutex
	pubMu sync.Mutex

	stopCh chan struct{}
	wg     sync.WaitGroup
	closed atomic.Bool

	InsertedTotal atomic.Uint64
	DeletedTotal  atomic.Uint64
	SealedCount   atomic.Uint64
	MergedCount   atomic.Uint64
}

func NewIndex(schema *Schema, facetFields []string, opts Options) *Index {
	if opts.SealThresholdDocs <= 0 || opts.SealPeriod <= 0 || opts.MergeTrigger < 2 {
		opts = DefaultOptions()
	}
	ix := &Index{
		Schema: schema,
		Facets: NewFacetDictionary(facetFields),
		opts:   opts,
		idMap:  make(map[string]docLoc, 1<<12),
		stopCh: make(chan struct{}),
	}
	ix.live = newLiveBuffer(schema, len(facetFields))
	ix.wg.Add(2)
	go ix.sealLoop()
	go ix.mergeLoop()
	return ix
}

func (ix *Index) Insert(d *Document) {
	ix.InsertBatch([]*Document{d})
}

func (ix *Index) currentLive() *liveBuffer {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return ix.live
}

func (ix *Index) InsertBatch(docs []*Document) {
	for _, d := range docs {
		ix.live.append(d, ix.Schema, ix.Facets)
		ix.InsertedTotal.Add(1)
	}
	if ix.currentLive().searchableSize() >= ix.opts.SealThresholdDocs {
		ix.sealLive()
	}
}

func (ix *Index) Delete(extID string) bool {
	ix.delMu.Lock()
	defer ix.delMu.Unlock()

	ix.idMu.RLock()
	loc, ok := ix.idMap[extID]
	ix.idMu.RUnlock()
	if ok {
		if loc.seg.tombstone(loc.doc) {
			ix.DeletedTotal.Add(1)
		}
		ix.idMu.Lock()
		delete(ix.idMap, extID)
		ix.idMu.Unlock()
		return true
	}
	return ix.live.markDeleted(extID)
}

func (ix *Index) Update(extID string, d *Document) {
	ix.Delete(extID)
	d.ExtID = extID
	ix.Insert(d)
}

func (ix *Index) sealLive() {
	ix.mu.Lock()
	old := ix.live
	ix.live = newLiveBuffer(ix.Schema, len(ix.Facets.Names))
	ix.mu.Unlock()

	seg := old.seal(ix.Schema)
	if seg == nil {
		return
	}
	entries := make(map[string]docLoc, len(old.extIDs))
	old.mu.Lock()
	for i, ext := range old.extIDs {
		if old.pendingDel[ext] || ext == "" {
			continue
		}
		entries[ext] = docLoc{seg: seg, doc: uint32(i)}
	}
	old.mu.Unlock()

	ix.pubMu.Lock()
	ix.delMu.Lock()
	ix.mu.Lock()
	ix.segments = append(ix.segments, seg)
	ix.mu.Unlock()
	ix.idMu.Lock()
	for k, v := range entries {
		ix.idMap[k] = v
	}
	ix.idMu.Unlock()
	ix.delMu.Unlock()
	ix.pubMu.Unlock()
	ix.SealedCount.Add(1)
}

func (ix *Index) sealLoop() {
	defer ix.wg.Done()
	t := time.NewTicker(ix.opts.SealPeriod)
	defer t.Stop()
	for {
		select {
		case <-ix.stopCh:
			return
		case <-t.C:
			if ix.currentLive().searchableSize() > 0 {
				ix.sealLive()
			}
		}
	}
}

func (ix *Index) mergeLoop() {
	defer ix.wg.Done()
	t := time.NewTicker(50 * time.Millisecond)
	defer t.Stop()
	for {
		select {
		case <-ix.stopCh:
			return
		case <-t.C:
			ix.maybeMerge()
		}
	}
}

func (ix *Index) maybeMerge() {
	segs := ix.View()
	if len(segs) < ix.opts.MergeTrigger {
		return
	}
	fanIn := ix.opts.MergeMaxFanIn
	if fanIn < 2 {
		fanIn = 2
	}
	sortBySize(segs)
	k := fanIn
	if k > len(segs) {
		k = len(segs)
	}
	victims := segs[:k]

	merged, survivors := MergeSegments(victims, ix.Schema)
	if merged == nil {
		return
	}
	ix.publishMerge(victims, merged, survivors)
	ix.MergedCount.Add(uint64(len(victims)))
}

func sortBySize(segs []*Segment) {
	for i := 1; i < len(segs); i++ {
		for j := i; j > 0 && segs[j].numDocs < segs[j-1].numDocs; j-- {
			segs[j], segs[j-1] = segs[j-1], segs[j]
		}
	}
}

func (ix *Index) publishMerge(victims []*Segment, merged *Segment, survivors [][]uint32) {
	victimSet := make(map[*Segment]bool, len(victims))
	for _, v := range victims {
		victimSet[v] = true
	}

	lateDeleted := make([]map[uint32]struct{}, len(victims))
	idRewrites := make([]struct {
		ext   string
		doc   uint32
	}, 0)

	ix.pubMu.Lock()
	defer ix.pubMu.Unlock()
	ix.delMu.Lock()
	defer ix.delMu.Unlock()

	base := uint32(0)
	for vi, v := range victims {
		ld := map[uint32]struct{}{}
		for li, srcDoc := range survivors[vi] {
			newDoc := base + uint32(li)
			ext := string(v.extArena[v.extOffs[srcDoc]:v.extOffs[srcDoc+1]])
			if v.IsDeleted(srcDoc) {
				merged.tombstone(newDoc)
				ld[srcDoc] = struct{}{}
			} else {
				idRewrites = append(idRewrites, struct {
					ext   string
					doc   uint32
				}{ext, newDoc})
			}
		}
		lateDeleted[vi] = ld
		base += uint32(len(survivors[vi]))
	}

	ix.mu.Lock()
	out := ix.segments[:0:0]
	for _, s := range ix.segments {
		if !victimSet[s] {
			out = append(out, s)
		}
	}
	ix.segments = append(out, merged)
	ix.mu.Unlock()

	ix.idMu.Lock()
	for _, rw := range idRewrites {
		ix.idMap[rw.ext] = docLoc{seg: merged, doc: rw.doc}
	}
	for vi, v := range victims {
		for _, srcDoc := range survivors[vi] {
			if _, bad := lateDeleted[vi][srcDoc]; bad {
				ext := string(v.extArena[v.extOffs[srcDoc]:v.extOffs[srcDoc+1]])
				delete(ix.idMap, ext)
			}
		}
	}
	ix.idMu.Unlock()
}

func (ix *Index) View() []*Segment {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	out := make([]*Segment, len(ix.segments))
	copy(out, ix.segments)
	return out
}

func (ix *Index) SegmentCount() int {
	ix.mu.RLock()
	defer ix.mu.RUnlock()
	return len(ix.segments)
}

type CorpusStats struct {
	Segments         int
	LiveDocs         int
	NumDocs          uint64
	SumFieldLens     []uint64
	AvgFieldLens     []float64
	BytesPostings    int64
	BytesRawEstimate int64
	Tombstones       uint64
}

func (ix *Index) Stats() CorpusStats {
	nf := ix.Schema.NumFields()
	st := CorpusStats{SumFieldLens: make([]uint64, nf), AvgFieldLens: make([]float64, nf)}
	segs := ix.View()
	st.Segments = len(segs)
	for _, s := range segs {
		raw := s.RawNumDocs()
		del := s.DeletedCount()
		liveN := raw - del
		st.NumDocs += uint64(liveN)
		st.Tombstones += uint64(del)
		st.BytesPostings += s.bytesPostings
		st.BytesRawEstimate += s.bytesRawEstimate
		for f := 0; f < nf; f++ {
			var sum uint64
			if del == 0 {
				for _, v := range s.fieldLens[f] {
					sum += uint64(v)
				}
			} else {
				for d := uint32(0); d < raw; d++ {
					if !s.IsDeleted(d) {
						sum += uint64(s.fieldLens[f][d])
					}
				}
			}
			st.SumFieldLens[f] += sum
		}
	}
	for f := 0; f < nf; f++ {
		if st.NumDocs > 0 {
			st.AvgFieldLens[f] = float64(st.SumFieldLens[f]) / float64(st.NumDocs)
		}
	}
	st.LiveDocs = ix.currentLive().searchableSize()
	return st
}

func (ix *Index) Close() {
	if ix.closed.Swap(true) {
		return
	}
	close(ix.stopCh)
	ix.wg.Wait()
}
