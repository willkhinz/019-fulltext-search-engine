package search

import (
	"fts/internal/index"
)

const noField = index.FieldID(255)

type Node interface {
	collectTerms(out map[index.FieldID]map[string]struct{})
}

func addTerm(out map[index.FieldID]map[string]struct{}, f index.FieldID, term string) {
	m := out[f]
	if m == nil {
		m = map[string]struct{}{}
		out[f] = m
	}
	m[term] = struct{}{}
}

type TermNode struct {
	Field index.FieldID
	Term  string
	Drop  bool
}

func (n *TermNode) collectTerms(out map[index.FieldID]map[string]struct{}) {
	if n.Drop {
		return
	}
	addTerm(out, n.Field, n.Term)
}

type PhraseNode struct {
	Field index.FieldID
	Terms []string
	Slop  int
}

func (n *PhraseNode) collectTerms(out map[index.FieldID]map[string]struct{}) {
	for _, t := range n.Terms {
		addTerm(out, n.Field, t)
	}
}

type AndNode struct{ Kids []Node }

func (n *AndNode) collectTerms(out map[index.FieldID]map[string]struct{}) {
	for _, k := range n.Kids {
		k.collectTerms(out)
	}
}

type OrNode struct{ Kids []Node }

func (n *OrNode) collectTerms(out map[index.FieldID]map[string]struct{}) {
	for _, k := range n.Kids {
		k.collectTerms(out)
	}
}

type NotNode struct{ Kid Node }

func (n *NotNode) collectTerms(out map[index.FieldID]map[string]struct{}) {}

type MatchAllNode struct{}

func (n *MatchAllNode) collectTerms(out map[index.FieldID]map[string]struct{}) {}

func expandDefaults(n Node, schema *index.Schema) Node {
	switch t := n.(type) {
	case *TermNode:
		if t.Drop {
			return &MatchAllNode{}
		}
		if t.Field == noField {
			return orAcross(schema, func(f index.FieldID) Node {
				return &TermNode{Field: f, Term: t.Term}
			})
		}
		return t
	case *PhraseNode:
		if t.Field == noField {
			return orAcross(schema, func(f index.FieldID) Node {
				return &PhraseNode{Field: f, Terms: t.Terms, Slop: t.Slop}
			})
		}
		return t
	case *AndNode:
		for i, k := range t.Kids {
			t.Kids[i] = expandDefaults(k, schema)
		}
		return t
	case *OrNode:
		for i, k := range t.Kids {
			t.Kids[i] = expandDefaults(k, schema)
		}
		return t
	case *NotNode:
		t.Kid = expandDefaults(t.Kid, schema)
		return t
	default:
		return t
	}
}

func orAcross(schema *index.Schema, mk func(index.FieldID) Node) Node {
	var kids []Node
	for _, f := range schema.DefaultFields {
		kids = append(kids, mk(f))
	}
	if len(kids) == 0 {
		return &MatchAllNode{}
	}
	if len(kids) == 1 {
		return kids[0]
	}
	return &OrNode{Kids: kids}
}
