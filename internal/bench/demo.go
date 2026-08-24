package bench

import (
	"fmt"
	"strings"
	"time"

	"fts/internal/index"
	"fts/internal/search"
)

type DemoDoc struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Category string   `json:"category"`
	Tags     []string `json:"tags"`
}

var demoDocs = []DemoDoc{
	{ID: "1", Title: "Introduction to Information Retrieval", Body: "Covers inverted indexes, boolean retrieval, ranked retrieval and evaluation of search engines with standard test collections.", Category: "books", Tags: []string{"classic", "ir"}},
	{ID: "2", Title: "BM25 and Probabilistic Relevance Framework", Body: "The bm25 scoring model adds term frequency saturation and document length normalization on top of the binary independence model.", Category: "papers", Tags: []string{"ranking"}},
	{ID: "3", Title: "Compression of Postings Lists", Body: "Variable byte encoding and delta coding compress postings lists; skip lists accelerate intersections over compressed blocks.", Category: "papers", Tags: []string{"compression"}},
	{ID: "4", Title: "Real Time Search Indexing", Body: "Segment based architectures allow near real time updates while queries read immutable segments without blocking writers.", Category: "systems", Tags: []string{"architecture"}},
	{ID: "5", Title: "Phrase Queries and Positional Indexes", Body: "Positional inverted indexes store token positions enabling phrase queries such as \"variable byte encoding\" and proximity search.", Category: "papers", Tags: []string{"queries"}},
	{ID: "6", Title: "Search Engines at Scale", Body: "Large scale web search engines shard indexes across machines and merge tiered segments in the background to control query latency.", Category: "systems", Tags: []string{"scale"}},
}

func RunDemo() (string, error) {
	schema := makeBenchSchema()
	ix := index.NewIndex(schema, []string{"category", "tag"}, index.DefaultOptions())
	defer ix.Close()
	for _, d := range demoDocs {
		ix.Insert(&index.Document{
			ExtID:  d.ID,
			Fields: map[string]string{"title": d.Title, "body": d.Body},
			Facets: map[string][]string{"category": {d.Category}, "tag": d.Tags},
		})
	}
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st := ix.Stats()
		if st.NumDocs == uint64(len(demoDocs)) && st.LiveDocs == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}

	var b strings.Builder
	queries := []struct {
		label  string
		q      string
		facets []string
	}{
		{"term query (stemmed)", "compression", nil},
		{"bag of words ranked by BM25", "phrase proximity positional", nil},
		{"field scoped", "title:indexing", nil},
		{"boolean", "bm25 AND saturation NOT compression", nil},
		{"exact phrase", "\"variable byte encoding\"", nil},
		{"proximity within 4 words", "\"inverted indexes retrieval\"~4 OR \"positional indexes phrase\"~3", nil},
		{"with facet aggregation", "search engines OR indexing", []string{"category", "tag"}},
	}
	for _, tc := range queries {
		res, err := search.Search(ix, search.SearchRequest{Query: tc.q, TopK: 5, FacetFields: tc.facets, Scorer: &search.BM25{K1: 1.2, B: 0.75}})
		if err != nil {
			return b.String(), fmt.Errorf("demo query %q: %w", tc.q, err)
		}
		fmt.Fprintf(&b, "== %s\n   query: %s\n   total matches: %d\n", tc.label, tc.q, res.TotalMatches)
		for i, h := range res.Hits {
			var title string
			for _, d := range demoDocs {
				if d.ID == h.ExtID {
					title = d.Title
				}
			}
			fmt.Fprintf(&b, "   %d. [%s] %.60s (score %.3f)\n", i+1, h.ExtID, title, h.Score)
		}
		for fname, counts := range res.Facets {
			fmt.Fprintf(&b, "   facets %s: %v\n", fname, counts)
		}
		b.WriteString("\n")
	}
	return b.String(), nil
}
