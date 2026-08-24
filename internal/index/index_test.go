package index

import (
	"fmt"
	"reflect"
	"testing"
	"time"

	"fts/internal/analysis"
)

func testSchema() *Schema {
	body := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	title := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	return NewSchema([]FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: title},
		{Name: "body", Weight: 1.0, Analyzer: body},
	}, []string{"title", "body"})
}

func makeSeg(t *testing.T, docs []map[string]string) *Segment {
	t.Helper()
	schema := testSchema()
	lb := newLiveBuffer(schema, 0)
	for i, d := range docs {
		lb.append(&Document{
			ExtID:  fmt.Sprintf("doc%d", i),
			Fields: d,
		}, schema, nil)
	}
	seg := lb.seal(schema)
	if seg == nil {
		t.Fatal("seal produced nothing")
	}
	return seg
}

func TestBlockRoundtrip(t *testing.T) {
	posts := []postingRaw{
		{doc: 3, tf: 2, pos: []uint32{1, 7}},
		{doc: 10, tf: 1, pos: []uint32{4}},
		{doc: 11, tf: 3, pos: []uint32{0, 2, 9}},
	}
	enc := newSealEncoder()
	seg := &Segment{schema: testSchema(), fields: []map[string]*TermEntry{{}}}
	seg.fields[0] = map[string]*TermEntry{}
	seg.writeTerm(enc, 0, "x", posts)

	te := seg.Lookup(0, "x")
	if te == nil || te.df != 3 {
		t.Fatalf("bad term entry %+v", te)
	}
	it := NewPostingsIter(seg, 0, te)
	var got []postingRaw
	for it.Next() {
		got = append(got, postingRaw{doc: it.Doc(), tf: it.TF()})
		ps := it.Positions()
		cp := make([]uint32, len(ps))
		copy(cp, ps)
		got[len(got)-1].pos = cp
	}
	if !reflect.DeepEqual(got, posts) {
		t.Fatalf("roundtrip mismatch:\n got %+v\nwant %+v", got, posts)
	}
}

func TestIteratorAdvanceSkipping(t *testing.T) {
	var posts []postingRaw
	for d := uint32(0); d < 1000; d += 3 {
		posts = append(posts, postingRaw{doc: d, tf: 1, pos: []uint32{0}})
	}
	enc := newSealEncoder()
	seg := &Segment{schema: testSchema()}
	seg.fields = []map[string]*TermEntry{{}}
	seg.writeTerm(enc, 0, "t", posts)
	te := seg.Lookup(0, "t")

	targets := []uint32{0, 2, 3, 500, 501, 999, 1000, 1001}
	for _, target := range targets {
		it := NewPostingsIter(seg, 0, te)
		ok := it.Advance(target)
		want := -1
		for _, p := range posts {
			if p.doc >= target {
				want = int(p.doc)
				break
			}
		}
		if want < 0 {
			if ok {
				t.Fatalf("target %d: expected EOF", target)
			}
			continue
		}
		if !ok || it.Doc() != uint32(want) {
			t.Fatalf("target %d: got %v want %d", target, ok, want)
		}
	}

	it := NewPostingsIter(seg, 0, te)
	seq := []uint32{}
	for it.Next() {
		seq = append(seq, it.Doc())
	}
	var expectSeq []uint32
	for _, p := range posts {
		expectSeq = append(expectSeq, p.doc)
	}
	if !reflect.DeepEqual(seq, expectSeq) {
		t.Fatal("sequential scan mismatch")
	}
}

func TestLiveSealAndDelete(t *testing.T) {
	schema := testSchema()
	lb := newLiveBuffer(schema, 0)
	docs := []string{"the quick brown fox", "lazy dogs sleep", "quick quick fox run"}
	for i, text := range docs {
		lb.append(&Document{ExtID: fmt.Sprintf("e%d", i), Fields: map[string]string{"body": text}}, schema, nil)
	}
	lb.markDeleted("e1")
	seg := lb.seal(schema)
	if seg == nil {
		t.Fatal("nil segment")
	}
	if seg.NumDocs() != 2 || seg.RawNumDocs() != 2 {
		t.Fatalf("numdocs %d raw %d", seg.NumDocs(), seg.RawNumDocs())
	}
	te := seg.Lookup(1, "quick")
	if te == nil || te.df != 2 {
		t.Fatalf("df for quick: %+v", te)
	}
	if seg.Lookup(1, "lazy") != nil {
		t.Fatal("deleted live doc leaked into segment")
	}
	if !seg.tombstone(0) {
		t.Fatal("tombstone failed")
	}
	if seg.tombstone(0) {
		t.Fatal("double tombstone accepted")
	}
	if seg.NumDocs() != 1 {
		t.Fatalf("numdocs after tombstone %d", seg.NumDocs())
	}
	if !seg.IsDeleted(0) || seg.IsDeleted(1) {
		t.Fatal("tombstone state wrong")
	}
	if seg.ExtID(1) != "e2" {
		t.Fatalf("extid %q", seg.ExtID(1))
	}
	if seg.FieldLen(1, 0) != 4 || seg.FieldLen(1, 1) != 4 {
		t.Fatalf("field lens wrong %d %d", seg.FieldLen(1, 0), seg.FieldLen(1, 1))
	}
}

func TestIndexEndToEnd(t *testing.T) {
	opts := DefaultOptions()
	opts.SealThresholdDocs = 8
	opts.SealPeriod = 30 * time.Millisecond
	opts.MergeTrigger = 3
	schema := testSchema()
	ix := NewIndex(schema, []string{"category"}, opts)
	defer ix.Close()

	total := 40
	for i := 0; i < total; i++ {
		ix.Insert(&Document{
			ExtID:  fmt.Sprintf("d%03d", i),
			Fields: map[string]string{"title": fmt.Sprintf("title about engines number %d", i), "body": "engines combustion thermal efficiency study"},
			Facets: map[string][]string{"category": {fmt.Sprintf("cat%d", i%4)}},
		})
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ix.Stats().NumDocs == uint64(total) && ix.live.searchableSize() == 0 {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	st := ix.Stats()
	if st.NumDocs != uint64(total) {
		t.Fatalf("expected all docs searchable, got %d live=%d", st.NumDocs, st.LiveDocs)
	}
	if ok := ix.Delete("d000"); !ok {
		t.Fatal("delete failed")
	}
	if ix.Delete("nope") {
		t.Fatal("delete of unknown id succeeded")
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ix.Stats().NumDocs == uint64(total-1) {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	if got := ix.Stats().NumDocs; got != uint64(total-1) {
		t.Fatalf("post-delete numdocs %d", got)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ix.MergedCount.Load() > 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if ix.MergedCount.Load() == 0 {
		t.Fatal("merges never triggered")
	}
}

func TestMergePreservesContent(t *testing.T) {
	schema := testSchema()
	segs := make([]*Segment, 3)
	extIDs := [][]string{}
	allTerms := map[string]int{}
	idx := 0
	for s := 0; s < 3; s++ {
		lb := newLiveBuffer(schema, 0)
		var ids []string
		for i := 0; i < 20; i++ {
			text := fmt.Sprintf("alpha beta gamma word%d shared%d", idx%7, idx%3)
			id := fmt.Sprintf("m%d", idx)
			idx++
			lb.append(&Document{ExtID: id, Fields: map[string]string{"body": text}}, schema, nil)
			ids = append(ids, id)
			for _, w := range analysis.Tokenize(text) {
				allTerms[w]++
			}
		}
		segs[s] = lb.seal(schema)
		extIDs = append(extIDs, ids)
	}

	segs[0].tombstone(0)
	segs[2].tombstone(19)

	merged, survivors := MergeSegments(segs, schema)
	if merged == nil {
		t.Fatal("nil merge")
	}
	wantDocs := 60 - 2
	if merged.NumDocs() != uint32(wantDocs) {
		t.Fatalf("merged docs %d want %d", merged.NumDocs(), wantDocs)
	}
	count := 0
	for vi := range segs {
		count += len(survivors[vi])
	}
	if count != wantDocs {
		t.Fatalf("survivors %d", count)
	}
	shared3 := merged.Lookup(1, "shared2")
	if shared3 == nil || shared3.df != 20 {
		t.Fatalf("shared2 df %v want 20", shared3)
	}
	word6 := merged.Lookup(1, "word6")
	if word6 == nil {
		t.Fatal("word6 missing")
	}
	if merged.Lookup(1, "nosuch") != nil {
		t.Fatal("phantom term")
	}
	it := NewPostingsIter(merged, 1, word6)
	prev := int64(-1)
	n := 0
	for it.Next() {
		d := int64(it.Doc())
		if d <= prev {
			t.Fatal("merged postings not ascending")
		}
		prev = d
		n++
	}
	if n != int(word6.df) {
		t.Fatalf("iter docs %d df %d", n, word6.df)
	}
}

func TestTombstonesChunks(t *testing.T) {
	tb := &Tombstones{}
	for _, d := range []uint32{0, 1, 1023, 1024, 5000, 100_000} {
		tb.Add(d)
		tb.Add(d)
	}
	for _, d := range []uint32{0, 1, 1023, 1024, 5000, 100_000} {
		if !tb.Has(d) {
			t.Fatalf("missing %d", d)
		}
	}
	for _, d := range []uint32{2, 1025, 99999} {
		if tb.Has(d) {
			t.Fatalf("false positive %d", d)
		}
	}
	if tb.Count() != 6 {
		t.Fatalf("count %d", tb.Count())
	}
}
