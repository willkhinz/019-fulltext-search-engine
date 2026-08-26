# fts — an in-memory full-text search engine in Go

`fts` is a pure-Go (stdlib-only) in-memory full-text search engine: documents are tokenized, Porter-stemmed, and indexed into a positional inverted index stored as varint delta-compressed 128-posting blocks inside immutable segments; writes land in a thread-safe live buffer that is periodically sealed into segments and merged in the background, deletes use chunked tombstone bitmaps, and queries support boolean operators, field scoping, exact-phrase and proximity matching, BM25/TF-IDF ranked top-K retrieval, and facet aggregation — plus a benchmark suite that validates correctness against a brute-force oracle and measures relevance on the Cranfield-1400 collection.

## Features

**Text analysis** (`internal/analysis`)
- Unicode-aware tokenizer (`unicode.IsLetter`/`IsDigit`) with an ASCII fast-path lowercase; tokens longer than 64 bytes are dropped.
- Full Porter stemmer implementation, regression-tested against the official 23,531-word Porter corpus (`testdata/voc.txt` → `testdata/output.txt`) plus hand-picked vectors.
- 128-entry English stopword list; optional stopword dropping preserves original token positions so phrases still align.

**Indexing** (`internal/index`)
- Multi-field schema: each field has its own analyzer and a numeric boost weight; a set of *default fields* receives unscoped query terms.
- Positional inverted index: postings encoded as varint doc-ID deltas, term frequencies, and position deltas in fixed 128-doc blocks with precomputed block headers (`BlockHdr{lastDoc, nDocs, off, docLen, tfLen, posLen}`).
- Near-real-time ingestion: a mutex-guarded `liveBuffer` accepts inserts; a background sealer turns it into an immutable `Segment` every `SealPeriod`, or immediately when `SealThresholdDocs` is exceeded; `Flush()` seals synchronously.
- Deletes via tombstones: a chunked bitmap (1,024 docs/chunk = 16×uint64 words) using copy-on-write `atomic.Pointer` chunks, so readers never take a write lock; deleting docs still in the live buffer drops them at seal time.
- Background merger: every 50 ms, when segments ≥ `MergeTrigger`, the smallest `MergeMaxFanIn` segments are k-way merged (tombstoned docs dropped, doc IDs remapped, id map rewritten under locks); `ForceMergeAll()` merges down to one segment and purges tombstones.
- Facets: string values interned per facet field into dense uint32 IDs (`FacetDictionary`); per-document values stored CSR-style (`FacetData{offs, vals}`).
- Live corpus statistics: `Stats()` reports segment count, live docs, tombstones, per-field sum/avg lengths, postings bytes, and raw-size estimate (compression ratio).

**Search** (`internal/search`)
- Query language parsed by a recursive-descent parser: terms, quoted phrases with optional slop (`"..."~N`), `AND` / `OR` / `NOT` (uppercase keywords), parentheses, `field:value` scoping, `*` match-all. Bare adjacent terms are implicitly OR'd; negations combine as `AND(NOT ...)`.
- Queries are analyzed with the same analyzer chain as indexing (stemmed, stopword handling); unscoped terms/phrases expand to OR across all default fields; stopword-only terms degrade to match-all rather than empty results.
- Iterator-based evaluation compiled per segment: postings iterators skip whole compressed blocks via binary search on `lastDoc` (`Advance(target)`); AND uses driver + advance filtering; OR uses a heap merge with duplicate suppression; NOT is set-difference against match-all.
- Exact-phrase verification does binary search over position lists; slop uses a sliding-window minimum-span check (span between first/last term ≤ slop).
- Pluggable `Scorer` interface: BM25 (`k1`, `b`) and TF-IDF included; scores are summed across query terms weighted by field boost.
- Top-K retrieval with a bounded min-heap, deterministic tie-breaking (score, then segment/doc order); result includes `TotalMatches`, facet counts over the matched set, and elapsed microseconds.

**Benchmarking** (`internal/bench`)
- Seeded synthetic corpus generator (2,759-word vocabulary, Zipf-ish sampling, 6-word topics with morphological variants) and a brute-force **oracle** reference engine; randomized query trees are differentially compared engine-vs-oracle.
- Cranfield-1400 loader (`.I/.T/.A/.B/.W`, `.qry`, `cranqrel` grades) with nDCG@10/20/100, MAP, and P@10; BM25 grid search (k1 × b × title-weight) tuned on a random half of queries, evaluated on the held-out half.
- Scale harness (default 1M docs): build throughput, latency percentiles per query kind, concurrent QPS, peak RSS sampling, postings compression ratio.
- Concurrent read/write stress harness: writer/reader goroutines with a ground-truth ledger, freshness probes (insert-to-searchable latency), and post-force-merge document-frequency drift audit.
- Intersection microbenchmark comparing block-skipping iterator intersection vs naive two-pointer vs nested-loop scans.

## Architecture

```
fts/
├── go.mod                      module fts, go 1.26.1, zero dependencies
├── third_party/cranfield/      Cranfield test collection (docs, queries, qrels)
└── internal/
    ├── analysis/               tokenizer, Porter stemmer, stopwords, Analyzer
    ├── compress/               varint encode/decode, delta encoder
    ├── index/                  schema, live buffer, segments, iterators,
    │                           tombstones, merge, facets, Index orchestrator
    ├── search/                 query lexer/parser, AST, iterator compiler,
    │                           phrase matcher, scorers, Search()
    └── bench/                  corpus generator, oracle, metrics, Cranfield /
                                scale / stress / intersection / correctness
                                harnesses (invoked from tests)
```

All packages live under `internal/`, i.e. they are importable only from within module `fts`. There is no `main` package — everything is a library API driven by tests.

### Write path

1. `Index.Insert`/`InsertBatch` appends analyzed postings to a `liveBuffer`: per-field `map[term]*liveList{docs, tfs, [][]positions}` in arrival order, plus field lengths, external IDs (arena + offsets), and facet builders. Duplicate `ExtID`s are ignored; deletes of live docs are recorded in `pendingDel`.
2. When the live buffer reaches `SealThresholdDocs` searchable docs, or every `SealPeriod`, `sealLive` swaps in a fresh buffer and compacts the old one into an immutable `Segment` (pending deletions are physically dropped and doc IDs remapped). Segments are published atomically behind `mu`; the ExtID→location map is republished behind `idMu` (lock order: `pubMu → delMu → mu/idMu`).
3. A 50 ms `mergeLoop` triggers `MergeSegments` on the smallest `fan-in` segments once `MergeTrigger` segments accumulate. Merging rebuilds the union term dictionary, remaps surviving doc IDs contiguously, copies ext IDs/facets/field lengths, and re-encodes postings through the same block encoder. `publishMerge` then tombstones late deletions in the new segment and rewrites/removes id-map entries before swapping the segment list.

### Segment layout

- `Segment.fields[f][term] → TermEntry{df, []BlockHdr}`; postings bytes live in one shared `arena`. Each block stores, back to back: varint doc-ID deltas (relative to previous block's last doc), varint tfs, and per-posting varint position deltas. Headers record byte lengths of each region so decoding is O(block).
- `PostingsIter` decodes lazily: `Next` walks within a loaded block; `Advance(target)` binary-searches block headers on `lastDoc` and jumps straight to the right block (skip-list-style skipping without extra skip structures).
- `Tombstones` is a growable array of chunks; each chunk is 16 uint64 words behind an `atomic.Pointer` (copy-on-write), guarded by an RWMutex only on chunk-array growth — `Has(doc)` takes no locks in steady state.
- Deleted counts and per-field live length sums are maintained incrementally with atomics so `NumDocs()`/`SumFieldLen()` stay correct under deletion without rescans.

### Read path

`Search(ix, req)` parses the query once, expands default fields, collects the query's (field, stemmed-term) pairs, then for each segment: computes avgdl per field, compiles the AST into an iterator tree, and iterates matching docs. For each match it probes every query term's postings with `Advance(doc)` (exact TF lookup), sums `weight(field) × scorer.Score(tf, df, N, dl, avgdl)`, aggregates facet counts, and feeds a bounded min-heap of size TopK. Hits are popped in ascending order, reversed, and stably sorted descending. `TotalMatches` counts all matches regardless of TopK.

Phrase nodes compile to a `phraseIter` that aligns all term iterators onto common docs, then verifies either an exact consecutive sequence (`hasExactSequence`, binary search per offset) or, with slop, that some window covers all k terms within span ≤ slop (`minSpanWithin`).

### Why this shape

Immutable segments + a small mutable head is the classic Lucene-style design: readers traverse snapshot-like segment lists without blocking writers, merges amortize compaction, and tombstones make deletes O(1) until a merge purges them. Block-compressed delta postings keep the working set cache-friendly while header-indexed skipping keeps intersections sublinear.

## Requirements

- Go ≥ 1.26.1 (declared in `go.mod`; verified with `go1.26.1 darwin/arm64`).
- No external dependencies — standard library only.

## Build & Setup

Verified in this session:

```sh
go build ./...   # compiles all packages, no errors
go vet ./...     # clean, no findings
```

There is no binary target to install; the project is consumed as a library (see Limitations).

## Usage

The canonical end-to-end flow, as exercised by `internal/bench/demo.go` and `internal/search/search_test.go`:

```go
package main // hypothetical consumer inside module fts

import (
    "fts/internal/analysis"
    "fts/internal/index"
    "fts/internal/search"
)

func main() {
    schema := index.NewSchema([]index.FieldSpec{
        {Name: "title", Weight: 2.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})},
        {Name: "body", Weight: 1.0, Analyzer: analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})},
    }, []string{"title", "body"}) // default search fields

    ix := index.NewIndex(schema, []string{"category"}, index.DefaultOptions())
    defer ix.Close()

    ix.Insert(&index.Document{
        ExtID:  "a",
        Fields: map[string]string{"title": "quick fox", "body": "the quick brown fox jumps over the lazy dog"},
        Facets: map[string][]string{"category": {"animals"}},
    })

    res, err := search.Search(ix, search.SearchRequest{
        Query:       `(quick OR brown) AND title:study`,
        TopK:        10,
        FacetFields: []string{"category"},
        Scorer:      &search.BM25{K1: 1.2, B: 0.75}, // nil → DefaultBM25()
    })
    if err != nil {
        panic(err)
    }
    _ = res.Hits         // []Hit{ExtID, Score, Seg, Doc}
    _ = res.TotalMatches // uint64
    _ = res.Facets       // map["category"]map["animals"]int
    _ = res.TookMicros   // int64

    ix.Delete("a")            // tombstone (or drop from live buffer)
    ix.Update("a", doc)       // delete + insert (not atomic)
    ix.Flush()                // force-seal the live buffer now
    stats := ix.Stats()       // CorpusStats{Segments, NumDocs, Tombstones, ...}
    ix.ForceMergeAll()        // merge everything into one segment, purge tombstones
    _ = stats
}
```

### Query syntax (from the parser and its tests)

| Example | Meaning |
|---|---|
| `quick` | stemmed term, searched (OR) across default fields |
| `quick brown` | implicit OR of both terms |
| `quick AND dog` | explicit conjunction |
| `engines OR fox` | union |
| `quick NOT cats` / `NOT quick` | negation (set difference from match-all when alone) |
| `(quick OR brown) AND title:study` | grouping + field-scoped term |
| `title:indexing` | single-field term |
| `"variable byte encoding"` | exact phrase (positional) |
| `"brown quick"~2` | proximity: all terms within span ≤ 2 |
| `body:"over the lazy"` | field-scoped phrase containing stopword tokens |
| `*` | match all documents |

Keywords must be uppercase (`AND`/`OR`/`NOT`); lowercase forms are ordinary terms. Unknown field names return a parse error. A query consisting only of stopwords degrades to match-all.

### Demo harness

`bench.RunDemo()` builds a 6-document corpus and runs seven canned queries (stemmed term, bag-of-words, field-scoped, boolean, exact phrase, proximity, faceted) printing matches and facet counts. It is library code; nothing in the repo invokes it outside of Go callers.

### Benchmark entry points (library functions)

```go
bench.RunRelevance("../../third_party/cranfield", seed) // Cranfield IR evaluation
bench.RunScale(bench.DefaultScaleConfig())              // 1M-doc scale run
bench.RunStress(bench.DefaultStressConfig())            // concurrent churn
bench.RunIntersection(numDocs, seed, reps, allowNested) // postings intersect microbench
bench.RunCorrectness(numDocs, numQueries, seed)         // oracle differential test
```

Only `RunRelevance` is wired into a test (`TestCranfieldSmoke`).

## Running Tests & Benchmarks

Exact commands executed this session (macOS darwin/arm64, Apple M5, go1.26.1):

```sh
# whole suite, fresh (uncached)
time go test -count=1 ./...

# verbose, fast packages
go test -v -count=1 ./internal/analysis/ ./internal/compress/
go test -v -count=1 ./internal/index/ ./internal/search/

# benchmark package (dominated by four ~60 s probe tests)
go test -v -count=1 -timeout 20m ./internal/bench/

# micro-benchmarks
go test -bench . -benchmem -run '^$' ./internal/compress/
```

## Measured Results

Environment: Apple M5, macOS (darwin/arm64), Go 1.26.1.

**Tests — 33/33 pass, 0 failures** (`go test -count=1 ./...`, total wall time **4 m 06.9 s**):

| Package | Tests | Result | Wall |
|---|---|---|---|
| `internal/analysis` | 5 | PASS | 0.266–0.53 s |
| `internal/compress` | 2 (+2 benchmarks) | PASS | 0.17–0.66 s |
| `internal/index` | 9 | PASS | 0.33–0.91 s |
| `internal/search` | 11 | PASS | 0.60–1.19 s |
| `internal/bench` | 6 | PASS | 246.4–246.6 s |

Slowest individual tests (all PASS): `TestCorrectnessSmall` 60.53 s, `TestProbeDoc642` 60.19 s, `TestProbeNOTExtras` 60.25 s, `TestProbeNestedNOT` 60.24 s, `TestCranfieldSmoke` 4.86 s. The first four sit in a settle loop whose 60 s deadline always expires (merging is disabled in that harness — see Limitations).

**Cranfield-1400 relevance** (from `TestCranfieldSmoke`, which runs `bench.RunRelevance(dir, 42)`; measured output):

```
collection=cranfield-1400 docs=1400 queries=225 (tune split=112, eval split=113)
system                            nDCG@10   nDCG@20  nDCG@100      MAP    P@10
tfidf                              0.3409    0.3845    0.4425   0.2771  0.1805
bm25-default                       0.3677    0.4032    0.4583   0.3000  0.2018
bm25-tuned(k1=3.00 b=0.75 titleWeight=1.0)
                                   0.3558    0.3992    0.4580   0.2990  0.1938
tuned params selected on tune split: k1=3.00 b=0.75 titleWeight=1.0
```

**Varint micro-benchmarks** (`go test -bench . -benchmem ./internal/compress/`; each op encodes/decodes 1024 values):

```
BenchmarkEncode-10     1746344    655.8 ns/op    0 B/op    0 allocs/op
BenchmarkDecode-10     1616522    739.0 ns/op    0 B/op    0 allocs/op
```

**Unmeasured in this session** (harnesses exist but were not run — the scale defaults alone build 1M documents):

- `RunScale` throughput/latency/QPS/RSS numbers and postings compression ratio at 1M docs — unmeasured.
- `RunStress` QPS, freshness latencies, DF-drift audit outcome — unmeasured.
- `RunIntersection` skip/nested speedups — unmeasured.
- `RunCorrectness` standalone mismatch report (the equivalent oracle diff runs green inside `TestCorrectnessSmall`/`TestIndexIntegrity`, which passed) — unmeasured as a standalone report.
- `bench.RunDemo` console output — unmeasured.

No benchmark numbers above are fabricated; anything not listed is unmeasured.

## Fixed during documentation

None. The repository built cleanly (`go build ./...`), `go vet ./...` reported no findings, and the entire test suite passed on the untouched working tree. No source file was modified.

## Limitations & Known Issues

- **Library only.** There is no `main` package or CLI (despite `.gitignore` referencing an `fts` binary), and every package lives under `internal/`, so nothing here can be imported from another module. The benchmark harnesses are reachable only from Go code or the existing tests.
- **In-memory only.** No persistence, WAL, snapshots, or recovery; `Index.Close()` discards all data. Restarting means rebuilding.
- **`Update` is not atomic.** `Update(extID, doc)` performs delete-then-insert; concurrent readers may briefly observe the document missing.
- **Slow probe tests.** Four tests in `internal/bench` (`TestCorrectnessSmall`, `TestProbeDoc642`, `TestProbeNOTExtras`, `TestProbeNestedNOT`) build their fixture with merging disabled (`MergeTrigger = 1<<30`), so their "wait until ≤2 segments" loop always burns its full 60-second deadline even though they pass. They account for nearly all of the ~4-minute suite time. Several `zz_*_test.go` files are leftover debug/probe tests sitting alongside the regular suites.
- **Scoring cost model.** Every matching doc is probed against every query term's postings iterator (no WAND/max-score pruning), and phrase matching materializes full position lists per candidate doc; very frequent terms dominate query time.
- **Query-language quirks.** Operators are uppercase-only; field names are lowercased before lookup; `field:` applies only to the immediately following atom; slop semantics are unordered minimum span (first-to-last distance ≤ slop), not ordered edit distance.
- **Tokenization edge cases.** Tokens longer than 64 bytes are silently discarded; a hyphenated word splits into separate tokens (`co-op` → `co`, `op`).
- **Facet dictionary growth.** Facet values are interned forever; there is no eviction, and facet cardinality is unbounded by configuration.
- **Single-writer ingestion granularity.** `liveBuffer.append` serializes on one mutex; batch inserts reduce contention but the live buffer is not sharded.
- **Scale/stress/intersection results are unmeasured here** (see Measured Results), so performance claims beyond the Cranfield and micro-benchmark numbers cannot be made from this session's evidence.
