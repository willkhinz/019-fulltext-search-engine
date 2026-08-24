package index

import (
	"sync"
	"sync/atomic"
)

type chunk = [16]uint64

func chunkIndex(doc uint32) int { return int(doc >> 10) }

type Tombstones struct {
	mu     sync.RWMutex
	chunks []*atomic.Pointer[chunk]
}

func (t *Tombstones) Add(doc uint32) {
	t.mu.Lock()
	defer t.mu.Unlock()
	ci := chunkIndex(doc)
	for len(t.chunks) <= ci {
		t.chunks = append(t.chunks, nil)
	}
	if t.chunks[ci] == nil {
		p := &atomic.Pointer[chunk]{}
		p.Store(&chunk{})
		t.chunks[ci] = p
	}
	p := t.chunks[ci]
	old := *p.Load()
	nc := old
	w := (doc >> 6) & 15
	nc[w] |= 1 << (doc & 63)
	p.Store(&nc)
}

func (t *Tombstones) Has(doc uint32) bool {
	t.mu.RLock()
	ci := chunkIndex(doc)
	if ci >= len(t.chunks) {
		t.mu.RUnlock()
		return false
	}
	p := t.chunks[ci]
	t.mu.RUnlock()
	if p == nil {
		return false
	}
	c := p.Load()
	return (c[(doc>>6)&15]>>(doc&63))&1 == 1
}

func (t *Tombstones) Count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, p := range t.chunks {
		if p == nil {
			continue
		}
		for _, w := range *p.Load() {
			n += popcount(w)
		}
	}
	return n
}

func popcount(x uint64) int {
	n := 0
	for x != 0 {
		x &= x - 1
		n++
	}
	return n
}
