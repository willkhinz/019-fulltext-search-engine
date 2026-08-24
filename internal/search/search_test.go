package search

import (
	"fmt"
	"testing"
	"time"

	"fts/internal/analysis"
	"fts/internal/index"
)

func buildTestIndex(t *testing.T, docs []*index.Document) *index.Index {
	t.Helper()
	schema := testSchemaFor()
	ix := index.NewIndex(schema, []string{"category"}, index.Options{
		SealThresholdDocs: 4,
		SealPeriod:        20,
		MergeTrigger:      3,
		MergeMaxFanIn:     3,
	})
	for _, d := range docs {
		ix.Insert(d)
	}
	return ix
}

func ids(r *Result) map[string]bool {
	out := map[string]bool{}
	for _, h := range r.Hits {
		out[h.ExtID] = true
	}
	return out
}

var corpus = []*index.Document{
	{ExtID: "a", Fields: map[string]string{"title": "quick fox", "body": "the quick brown fox jumps over the lazy dog"}, Facets: map[string][]string{"category": {"animals"}}},
	{ExtID: "b", Fields: map[string]string{"title": "lazy dog", "body": "dogs sleep all day while quick cats run"}, Facets: map[string][]string{"category": {"animals"}}},
	{ExtID: "c", Fields: map[string]string{"title": "engines", "body": "combustion engines burn fuel for thermal efficiency"}, Facets: map[string][]string{"category": {"engineering"}}},
	{ExtID: "d", Fields: map[string]string{"title": "fox engine", "body": "foxes tested the combustion engine design"}, Facets: map[string][]string{"category": {"engineering"}}},
	{ExtID: "e", Fields: map[string]string{"title": "brown study", "body": "a brown bear in a brown forest studies engines"}, Facets: map[string][]string{"category": {"nature"}}},
}

func TestSearchTerm(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)
	r, err := Search(ix, SearchRequest{Query: "quick", TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	got := ids(r)
	want := map[string]bool{"a": true, "b": true}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("got %v want %v", got, want)
	}
	if r.TotalMatches != 2 {
		t.Fatalf("total %d", r.TotalMatches)
	}
}

func TestFieldScoped(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)
	r0, err0 := Search(ix, SearchRequest{Query: "title:fox", TopK: 10})
	if err0 != nil {
		t.Fatal(err0)
	}
	r := r0
	if !ids(r)["a"] || !ids(r)["d"] {
		t.Fatalf("field scope broken: %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: "body:fox OR body:fox", TopK: 10})
	if !ids(r)["a"] || !ids(r)["d"] {
		t.Fatalf("body fox wrong: %v", ids(r))
	}
}

func TestBooleanAndOrNot(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)

	r, _ := Search(ix, SearchRequest{Query: "quick AND dog", TopK: 10})
	wantAB := map[string]bool{"a": true, "b": true}
	if fmt.Sprint(ids(r)) != fmt.Sprint(wantAB) {
		t.Fatalf("AND wrong %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: "engines OR fox", TopK: 10})
	want := map[string]bool{"c": true, "d": true, "e": true, "a": true}
	if fmt.Sprint(ids(r)) != fmt.Sprint(want) {
		t.Fatalf("OR wrong %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: "quick NOT cats", TopK: 10})
	if !ids(r)["a"] || ids(r)["b"] {
		t.Fatalf("NOT wrong %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: "NOT quick", TopK: 10})
	want = map[string]bool{"c": true, "d": true, "e": true}
	if fmt.Sprint(ids(r)) != fmt.Sprint(want) {
		t.Fatalf("pure NOT wrong %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: "(quick OR brown) AND title:study", TopK: 10})
	if !ids(r)["e"] {
		t.Fatalf("grouped query wrong %v", ids(r))
	}
}

func TestPhraseQueries(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)

	r, err := Search(ix, SearchRequest{Query: `"quick brown"`, TopK: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !ids(r)["a"] || len(r.Hits) != 1 {
		t.Fatalf("phrase wrong %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: `"brown quick"`, TopK: 10})
	if len(r.Hits) != 0 {
		t.Fatalf("reversed phrase should not match %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: `"brown quick"~2`, TopK: 10})
	if !ids(r)["a"] {
		t.Fatalf("proximity should match %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: `body:"over the lazy"`, TopK: 10})
	if !ids(r)["a"] {
		t.Fatalf("phrase with stopword words failed %v", ids(r))
	}
	r, _ = Search(ix, SearchRequest{Query: `title:"quick fox"`, TopK: 10})
	if !ids(r)["a"] {
		t.Fatalf("scoped phrase failed %v", ids(r))
	}
}

func TestFacets(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)
	r, _ := Search(ix, SearchRequest{Query: "*", TopK: 100, FacetFields: []string{"category"}})
	cats := r.Facets["category"]
	if cats["animals"] != 2 || cats["engineering"] != 2 || cats["nature"] != 1 {
		t.Fatalf("facets wrong %v total=%d", cats, r.TotalMatches)
	}
	r, _ = Search(ix, SearchRequest{Query: "engines", TopK: 100, FacetFields: []string{"category"}})
	cats = r.Facets["category"]
	if cats["engineering"] < 2 {
		t.Fatalf("facet under query wrong %v", cats)
	}
}

func TestDeleteVisibility(t *testing.T) {
	ix := buildTestIndex(t, corpus)
	defer ix.Close()
	waitSearchable(t, ix, 5)
	ix.Delete("a")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		r0, err0 := Search(ix, SearchRequest{Query: "quick", TopK: 10}); if err0 != nil { t.Fatalf("query %q: %v", "quick", err0) }; r := r0
		if !ids(r)["a"] && ids(r)["b"] && r.TotalMatches == 1 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("deleted doc still visible")
}

func waitSearchable(t *testing.T, ix *index.Index, n int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if ix.Stats().NumDocs == uint64(n) && ix.Stats().LiveDocs == 0 {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("not searchable: %+v", ix.Stats())
}

func testSchemaFor() *index.Schema {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	title := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	return index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 2.0, Analyzer: title},
		{Name: "body", Weight: 1.0, Analyzer: stem},
	}, []string{"title", "body"})
}



