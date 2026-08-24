package search

import (
	"fmt"
	"strings"

	"fts/internal/analysis"
	"fts/internal/index"
)

type parser struct {
	schema  *index.Schema
	analyzer *analysis.Analyzer
	toks    []pTok
	pos     int
}

type pTok struct {
	kind pKind
	text string
	num  int
}

type pKind int

const (
	pWord pKind = iota
	pLParen
	pRParen
	pQuote
	pColon
	pTilde
	pAnd
	pOr
	pNot
	pEOF
)

func Parse(q string, schema *index.Schema) (Node, error) {
	var qa *analysis.Analyzer
	if len(schema.DefaultFields) > 0 {
		qa = schema.Fields[schema.DefaultFields[0]].Analyzer
	}
	if qa == nil {
		qa = queryAnalyzer
	}
	p := &parser{schema: schema, analyzer: qa, toks: lexQuery(q)}
	n, err := p.parseOr(noField)
	if err != nil {
		return nil, err
	}
	if p.peek().kind != pEOF {
		return nil, fmt.Errorf("unexpected token %q near position %d", p.peek().text, p.pos)
	}
	return n, nil
}

var queryAnalyzer = analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})

func lexQuery(q string) []pTok {
	var out []pTok
	i := 0
	for i < len(q) {
		c := q[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r':
			i++
		case c == '(':
			out = append(out, pTok{kind: pLParen})
			i++
		case c == ')':
			out = append(out, pTok{kind: pRParen})
			i++
		case c == '"':
			end := strings.IndexByte(q[i+1:], '"')
			if end < 0 {
				out = append(out, pTok{kind: pWord, text: q[i+1:]})
				i = len(q)
				break
			}
			out = append(out, pTok{kind: pQuote, text: q[i+1 : i+1+end]})
			i += end + 2
			for i < len(q) && q[i] == ' ' {
				i++
			}
			if i < len(q) && q[i] == '~' {
				i++
				start := i
				for i < len(q) && q[i] >= '0' && q[i] <= '9' {
					i++
				}
				n := 1
				if i > start {
					fmt.Sscanf(q[start:i], "%d", &n)
				}
				out = append(out, pTok{kind: pTilde, num: n})
			} else {
				out = append(out, pTok{kind: pTilde, num: 0})
			}
		case c == '~':
			i++
			start := i
			for i < len(q) && q[i] >= '0' && q[i] <= '9' {
				i++
			}
			n := 1
			if i > start {
				fmt.Sscanf(q[start:i], "%d", &n)
			}
			out = append(out, pTok{kind: pTilde, num: n})
		case c == ':':
			out = append(out, pTok{kind: pColon})
			i++
		case strings.HasPrefix(q[i:], "AND") && (i+3 >= len(q) || isSpaceByte(q[i+3])):
			out = append(out, pTok{kind: pAnd})
			i += 3
		case strings.HasPrefix(q[i:], "OR") && (i+2 >= len(q) || isSpaceByte(q[i+2])):
			out = append(out, pTok{kind: pOr})
			i += 2
		case strings.HasPrefix(q[i:], "NOT") && (i+3 >= len(q) || isSpaceByte(q[i+3])):
			out = append(out, pTok{kind: pNot})
			i += 3
		default:
			start := i
			for i < len(q) && !isSpaceByte(q[i]) && q[i] != '(' && q[i] != ')' && q[i] != ':' {
				i++
			}
			if i > start {
				out = append(out, pTok{kind: pWord, text: q[start:i]})
			} else {
				i++
			}
		}
	}
	out = append(out, pTok{kind: pEOF})
	return out
}

func isSpaceByte(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

func (p *parser) peek() pTok { return p.toks[p.pos] }

func (p *parser) parseOr(fld index.FieldID) (Node, error) {
	kids := []Node{}
	for {
		n, err := p.parseAnd(fld)
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
		if p.peek().kind == pOr {
			p.pos++
			continue
		}
		break
	}
	if len(kids) == 1 {
		return kids[0], nil
	}
	return &OrNode{Kids: kids}, nil
}

func (p *parser) parseAnd(fld index.FieldID) (Node, error) {
	var positives []Node
	var negatives []Node
	explicitAnd := false
	for {
		t := p.peek()
		if t.kind == pOr || t.kind == pRParen || t.kind == pEOF {
			break
		}
		if t.kind == pNot {
			p.pos++
			kid, err := p.parseAtom(fld)
			if err != nil {
				return nil, err
			}
			negatives = append(negatives, kid)
			continue
		}
		if t.kind == pAnd {
			p.pos++
			explicitAnd = true
			continue
		}
		n, err := p.parseAtom(fld)
		if err != nil {
			return nil, err
		}
		positives = append(positives, n)
	}

	buildCore := func() Node {
		if len(positives) == 0 {
			return &MatchAllNode{}
		}
		if len(positives) == 1 {
			return positives[0]
		}
		if explicitAnd {
			return &AndNode{Kids: positives}
		}
		return &OrNode{Kids: positives}
	}

	if len(negatives) > 0 {
		kids := []Node{buildCore()}
		for _, neg := range negatives {
			kids = append(kids, &NotNode{Kid: neg})
		}
		return &AndNode{Kids: kids}, nil
	}
	return buildCore(), nil
}

func (p *parser) parseAtom(fld index.FieldID) (Node, error) {
	t := p.peek()
	switch t.kind {
	case pLParen:
		p.pos++
		inner, err := p.parseOr(fld)
		if err != nil {
			return nil, err
		}
		if p.peek().kind != pRParen {
			return nil, fmt.Errorf("missing closing paren")
		}
		p.pos++
		return inner, nil
	case pWord:
		p.pos++
		if p.peek().kind == pColon {
			p.pos++
			fid, ok := p.schema.Field(strings.ToLower(t.text))
			if !ok {
				return nil, fmt.Errorf("unknown field %q", t.text)
			}
			return p.parseAtom(fid)
		}
		return p.wordNode(t.text, fld), nil
	case pQuote:
		p.pos++
		slop := 0
		if p.peek().kind == pTilde {
			slop = p.toks[p.pos].num
			p.pos++
		}
		terms := analyzePhrase(p.analyzer, t.text)
		if len(terms) == 0 {
			return &MatchAllNode{}, nil
		}
		if len(terms) == 1 && slop == 0 {
			return p.wordNode(terms[0], fld), nil
		}
		return &PhraseNode{Field: fld, Terms: terms, Slop: slop}, nil
	case pNot:
		p.pos++
		kid, err := p.parseAtom(fld)
		if err != nil {
			return nil, err
		}
		return &NotNode{Kid: kid}, nil
	default:
		return nil, fmt.Errorf("unexpected token kind %d near %q", t.kind, t.text)
	}
}

func (p *parser) wordNode(w string, fld index.FieldID) Node {
	terms := analyzePhrase(p.analyzer, w)
	if len(terms) == 0 {
		return &MatchAllNode{}
	}
	drop := len(terms) == 1 && analysis.IsStopWord(strings.ToLower(w))
	return &TermNode{Field: fld, Term: terms[0], Drop: drop}
}

func analyzePhrase(a *analysis.Analyzer, text string) []string {
	toks := a.Analyze(text)
	out := make([]string, 0, len(toks))
	for _, t := range toks {
		out = append(out, t.Term)
	}
	return out
}
