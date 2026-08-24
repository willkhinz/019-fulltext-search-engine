package index

func (ix *Index) ForceMergeAll() {
	for {
		segs := ix.View()
		if len(segs) <= 1 {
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
	}
}
