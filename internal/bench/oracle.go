package bench

import (
	"fmt"
	"math/rand"
	"sort"
	"strings"

	"fts/internal/analysis"
	"fts/internal/index"
)

type OracleField map[string][]uint32

type OracleDoc struct {
	fields map[int]OracleField
}

type Oracle struct {
	schema    *index.Schema
	docs      []*OracleDoc
	ids       []string
	idToIndex map[string]int
}

func NewOracle(schema *index.Schema) *Oracle {
	return &Oracle{schema: schema, idToIndex: map[string]int{}}
}

func (o *Oracle) Add(d *index.Document, analyzer *analysis.Analyzer) {
	od := &OracleDoc{fields: map[int]OracleField{}}
	for fname, text := range d.Fields {
		fid, ok := o.schema.Field(fname)
		if !ok {
			continue
		}
		fld := OracleField{}
		for _, tk := range analyzer.Analyze(text) {
			fld[tk.Term] = append(fld[tk.Term], uint32(tk.Pos))
		}
		od.fields[int(fid)] = fld
	}
	o.idToIndex[d.ExtID] = len(o.docs)
	o.ids = append(o.ids, d.ExtID)
	o.docs = append(o.docs, od)
}

type QSpec struct {
	Kind string
	Kids []QSpec
	Op   string

	Field      string
	Terms      []string
	RenderTerm []string
	Slop       int
	Negate     bool
}

func (s QSpec) renderWords() []string {
	if len(s.RenderTerm) > 0 {
		return s.RenderTerm
	}
	return s.Terms
}

func (s QSpec) Render() string {
	switch s.Kind {
	case "term":
		prefix := ""
		if s.Field != "" {
			prefix = s.Field + ":"
		}
		return prefix + s.renderWords()[0]
	case "phrase":
		prefix := ""
		if s.Field != "" {
			prefix = s.Field + ":"
		}
		body := "\"" + strings.Join(s.renderWords(), " ") + "\""
		if s.Slop > 0 {
			body += fmt.Sprintf("~%d", s.Slop)
		}
		return prefix + body
	case "not":
		return "(NOT " + s.Kids[0].Render() + ")"
	case "and", "or":
		parts := make([]string, len(s.Kids))
		for i, k := range s.Kids {
			parts[i] = k.Render()
		}
		op := " AND "
		if s.Kind == "or" {
			op = " OR "
		}
		return "(" + strings.Join(parts, op) + ")"
	default:
		return "*"
	}
}

func (o *Oracle) termIn(doc *OracleDoc, fid int, term string) bool {
	f, ok := doc.fields[fid]
	if !ok {
		return false
	}
	return len(f[term]) > 0
}

func (o *Oracle) phraseIn(doc *OracleDoc, fid int, terms []string, slop int) bool {
	f, ok := doc.fields[fid]
	if !ok {
		return false
	}
	lists := make([][]uint32, len(terms))
	for i, t := range terms {
		l := f[t]
		if len(l) == 0 {
			return false
		}
		lists[i] = l
	}
	if slop <= 0 {
		return oracleExactSequence(lists)
	}
	return oracleMinSpanWithin(lists, slop)
}

func (o *Oracle) evalSpec(doc *OracleDoc, s QSpec, defaults []int) bool {
	switch s.Kind {
	case "matchall":
		return true
	case "term":
		if len(s.RenderTerm) == 1 && analysis.IsStopWord(strings.ToLower(s.RenderTerm[0])) {
			return true
		}
		if s.Field == "" {
			for _, f := range defaults {
				if o.termIn(doc, f, s.Terms[0]) {
					return true
				}
			}
			return false
		}
		fid := o.fieldID(s.Field)
		return o.termIn(doc, fid, s.Terms[0])
	case "phrase":
		if s.Field == "" {
			for _, f := range defaults {
				if o.phraseIn(doc, f, s.Terms, s.Slop) {
					return true
				}
			}
			return false
		}
		return o.phraseIn(doc, o.fieldID(s.Field), s.Terms, s.Slop)
	case "not":
		return !o.evalSpec(doc, s.Kids[0], defaults)
	case "and":
		for _, k := range s.Kids {
			if !o.evalSpec(doc, k, defaults) {
				return false
			}
		}
		return true
	case "or":
		for _, k := range s.Kids {
			if o.evalSpec(doc, k, defaults) {
				return true
			}
		}
		return false
	default:
		return true
	}
}

func (o *Oracle) fieldID(name string) int {
	fid, _ := o.schema.Field(name)
	return int(fid)
}

func (o *Oracle) EvalAll(s QSpec) map[string]bool {
	var defaults []int
	for _, f := range o.schema.DefaultFields {
		defaults = append(defaults, int(f))
	}
	out := map[string]bool{}
	for i, d := range o.docs {
		if o.evalSpec(d, s, defaults) {
			out[o.ids[i]] = true
		}
	}
	return out
}

func oracleExactSequence(lists [][]uint32) bool {
	first := lists[0]
	for _, start := range first {
		match := true
		for off := 1; off < len(lists); off++ {
			want := start + uint32(off)
			list := lists[off]
			found := false
			lo, hi := 0, len(list)
			for lo < hi {
				mid := (lo + hi) / 2
				if list[mid] == want {
					found = true
					break
				} else if list[mid] < want {
					lo = mid + 1
				} else {
					hi = mid
				}
			}
			if !found {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

func oracleMinSpanWithin(lists [][]uint32, slop int) bool {
	type ev struct {
		pos  uint32
		term int
	}
	events := make([]ev, 0)
	for ti, l := range lists {
		for _, p := range l {
			events = append(events, ev{p, ti})
		}
	}
	sort.Slice(events, func(i, j int) bool {
		if events[i].pos != events[j].pos {
			return events[i].pos < events[j].pos
		}
		return events[i].term < events[j].term
	})
	k := len(lists)
	count := make([]int, k)
	covered := 0
	best := int64(1 << 62)
	left := 0
	for right := 0; right < len(events); right++ {
		t := events[right].term
		count[t]++
		if count[t] == 1 {
			covered++
		}
		for covered == k {
			span := int64(events[right].pos) - int64(events[left].pos)
			if span < best {
				best = span
			}
			lt := events[left].term
			count[lt]--
			if count[lt] == 0 {
				covered--
			}
			left++
		}
		if best <= int64(slop) {
			return true
		}
	}
	return false
}

var _ = fmt.Sprintf

var specAnalyzer = analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})

func stemTerms(words []string) (stemmed []string) {
	for _, tk := range specAnalyzer.Analyze(strings.Join(words, " ")) {
		stemmed = append(stemmed, tk.Term)
	}
	return
}

func GenQuerySpec(rng *rand.Rand, gen *Generator, depth int) QSpec {
	u := rng.Float64()
	fieldScoped := rng.Float64() < 0.25
	field := ""
	if fieldScoped {
		if rng.Intn(2) == 0 {
			field = "title"
		} else {
			field = "body"
		}
	}
	mkTerm := func() QSpec {
		raw := gen.QueryTerm()
		return QSpec{Kind: "term", Field: field, Terms: stemTerms([]string{raw}), RenderTerm: []string{raw}}
	}
	mkPhrase := func() QSpec {
		n := 2 + rng.Intn(2)
		topic := gen.topics[rng.Intn(len(gen.topics))]
		start := rng.Intn(len(topic) - n + 1)
		rawWords := make([]string, n)
		for i := 0; i < n; i++ {
			rawWords[i] = variant(topic[start+i], rng)
		}
		slop := 0
		if rng.Float64() < 0.4 {
			slop = 1 + rng.Intn(3)
		}
		return QSpec{Kind: "phrase", Field: field, Terms: stemTerms(rawWords), RenderTerm: rawWords, Slop: slop}
	}

	switch {
	case u < 0.35:
		return mkTerm()
	case u < 0.60:
		return mkPhrase()
	case u < 0.75 && depth < 3:
		op := "and"
		if rng.Intn(2) == 0 {
			op = "or"
		}
		kidField := field
		_ = kidField
		kids := []QSpec{genChild(rng, gen, depth+1), genChild(rng, gen, depth+1)}
		if rng.Float64() < 0.3 {
			kids = append(kids, genChild(rng, gen, depth+1))
		}
		return QSpec{Kind: op, Kids: kids}
	case u < 0.85 && depth < 3:
		return QSpec{Kind: "not", Kids: []QSpec{genChild(rng, gen, depth+1)}}
	case u < 0.95 && depth < 3:
		raw := gen.QueryTerm()
		kids := []QSpec{
			QSpec{Kind: "term", Field: "", Terms: stemTerms([]string{raw}), RenderTerm: []string{raw}},
			genChild(rng, gen, depth+1),
		}
		return QSpec{Kind: "and", Kids: kids}
	default:
		return QSpec{Kind: "matchall"}
	}
}

func genChild(rng *rand.Rand, gen *Generator, depth int) QSpec {
	s := GenQuerySpec(rng, gen, depth)
	return s
}
