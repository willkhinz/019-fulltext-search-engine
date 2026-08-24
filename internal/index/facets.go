package index

import "sync"

type FacetDictionary struct {
	mu    sync.RWMutex
	Names []string
	dicts []map[string]uint32
	revs  [][]string
}

func NewFacetDictionary(names []string) *FacetDictionary {
	fd := &FacetDictionary{Names: names}
	for range names {
		fd.dicts = append(fd.dicts, map[string]uint32{})
		fd.revs = append(fd.revs, nil)
	}
	return fd
}

func (fd *FacetDictionary) IndexOf(name string) int {
	for i := range fd.Names {
		if fd.Names[i] == name {
			return i
		}
	}
	return -1
}

func (fd *FacetDictionary) Intern(fname string, fi int, vals []string) []uint32 {
	fd.mu.Lock()
	defer fd.mu.Unlock()
	d := fd.dicts[fi]
	out := make([]uint32, 0, len(vals))
	seen := make(map[uint32]bool, len(vals))
	for _, v := range vals {
		id, ok := d[v]
		if !ok {
			id = uint32(len(fd.revs[fi]))
			d[v] = id
			fd.revs[fi] = append(fd.revs[fi], v)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func (fd *FacetDictionary) Name(fi int, id uint32) string {
	fd.mu.RLock()
	defer fd.mu.RUnlock()
	if fi >= len(fd.revs) || int(id) >= len(fd.revs[fi]) {
		return ""
	}
	return fd.revs[fi][id]
}
