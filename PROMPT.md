# Build: a full-text search engine with a real inverted index, BM25 ranking, and phrase/proximity queries at scale

Implement a full-text search engine from raw documents to ranked results: tokenization, an inverted index with positions, BM25 scoring, phrase and proximity queries, faceting, and index updates — at a scale where naive approaches fall over (tens of millions of documents), with measured relevance against a labeled benchmark, not just "it returns something."

## Why brutal
- A correct inverted index with positional information for phrase queries is straightforward at small scale; making it fast and memory-efficient at tens of millions of documents requires real compression (delta + variable-byte or similar for postings lists) and skip lists for fast intersection — implemented wrong, either correctness breaks (skip a posting) or performance falls off a cliff.
- BM25 with proper term saturation and length normalization looks simple on paper; getting the statistics (document frequency, average document length) right under concurrent index updates, and keeping them approximately correct without a full recompute, is a real systems problem.
- Phrase and proximity queries require efficient positional intersection across postings lists — naive nested loops are quadratic and unusable at scale; you need a merge-based algorithm with correct skip-list acceleration.
- Relevance quality has to be *measured* against a labeled relevance judgment set (queries with known relevant documents), using a real IR metric (nDCG or MAP) — an index that returns fast, plausible-looking, wrong-order results is a failure this project must be able to detect in itself.
- Real-time updates (documents added/deleted while queries run) must not corrupt in-flight query results or block indefinitely.

## Requirements
1. Tokenization and analysis pipeline (stemming, stop words, configurable per field) with positions retained.
2. Compressed inverted index with skip lists for fast postings intersection; report compression ratio and intersection speedup versus a naive implementation.
3. BM25 ranking with correctly maintained corpus statistics under concurrent updates.
4. Phrase and proximity (within-N-words) queries, boolean queries (AND/OR/NOT), and field-scoped queries, all combinable.
5. Faceted search / aggregation over structured fields alongside full-text queries.
6. Real-time incremental indexing: documents become searchable within a bounded latency of being added, without blocking concurrent queries or corrupting results.
7. Scale target: tens of millions of documents, with query latency reported as a distribution (not just median) at that scale.

## Harness and tests
- **Relevance benchmark, the centerpiece:** use a standard IR test collection (or construct one with real labeled relevance judgments for a large query set) and report nDCG or MAP against it, compared to a simple TF-IDF baseline to show BM25 tuning actually helps, and iterate on scoring/analysis until the numbers are genuinely good — report the actual measured metric honestly, including where it's mediocre.
- **Correctness of boolean/phrase/proximity logic:** for a large generated query set, compare your engine's result set (as a set of matching document IDs, ignoring ranking) against a naive brute-force scan implementation. Any mismatch is a hard correctness bug.
- **Postings intersection performance:** measure query latency versus naive (unindexed, unskip-listed) intersection at increasing document counts; show where and how much the skip-list/compression approach wins, with real numbers.
- **Concurrent update stress:** continuous document insertion/deletion while a query load runs; verify no crash, no corrupted results, and measure the actual latency from document write to it appearing in search results (freshness).
- **Scale test:** load tens of millions of documents (real or realistically synthesized text), report index size, build time, and query latency distribution (p50/p95/p99) under a realistic query mix.
- **Statistics drift check:** verify BM25 corpus statistics (avg doc length, doc frequency) stay accurate (within a stated tolerance) under heavy concurrent indexing churn, rather than silently drifting stale.

## Deliverable
A complete, buildable implementation plus the verification harness as a runnable CLI. Use git and commit incrementally so progress is inspectable. Write a README stating: the architecture and why you chose it, the invariants you rely on, your measured results against ground truth or the reference implementation, and an explicit limits section — what this cannot do, and why. Any number in the README you did not actually measure must be labeled unmeasured. Never report a metric you did not compute.

Scope note: this is a multi-day-sized problem for a human team. Do not deliver a sketch, a skeleton, a subset, or a "production-ready foundation". Build the real thing, run the harness, fix what it finds, and iterate until the numbers are genuinely good.

DO NOT ASK ME ANY QUESTIONS. MAKE ASSUMPTIONS. DO NOT STOP UNTIL YOU ARE CONVICTED OF THE PERFECTION OF YOUR WORK
