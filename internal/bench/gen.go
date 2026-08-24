package bench

import (
	"fmt"
	"math/rand"
	"strings"

	"fts/internal/index"
)

type GenDoc struct {
	ID       string
	Title    string
	Body     string
	Tags     []string
	Category string
	TopicIdx int
}

type Generator struct {
	rng      *rand.Rand
	vocab    []string
	topics   [][]string
	tagWords []string
	nCats    int
}

func NewGenerator(seed int64, numTopics int, nCats int) *Generator {
	g := &Generator{
		rng:   rand.New(rand.NewSource(seed)),
		vocab: baseWords,
		nCats: nCats,
	}
	g.tagWords = []string{"core", "review", "draft", "archived", "featured", "urgent", "legacy", "beta"}
	for t := 0; t < numTopics; t++ {
		topic := make([]string, 6)
		seen := map[string]bool{}
		for i := 0; i < 6; i++ {
			w := g.vocab[g.rng.Intn(len(g.vocab))]
			if seen[w] {
				i--
				continue
			}
			seen[w] = true
			topic[i] = w
		}
		g.topics = append(g.topics, topic)
	}
	return g
}

func (g *Generator) zipfWord() string {
	r := g.rng.Float64()
	rank := int(1.0 / (r + 0.005))
	if rank >= len(g.vocab) {
		rank = len(g.vocab) - 1 - g.rng.Intn(32)
		if rank < 0 {
			rank = 0
		}
	}
	return g.vocab[rank]
}

func (g *Generator) topicWord(topic []string) string {
	return topic[g.rng.Intn(len(topic))]
}

func variant(w string, r *rand.Rand) string {
	switch r.Intn(12) {
	case 0:
		return w + "s"
	case 1:
		return w + "ing"
	case 2:
		if len(w) > 3 {
			return w[:len(w)-1] + "ing"
		}
		return w + "ing"
	case 3:
		return w + "ed"
	case 4:
		if strings.HasSuffix(w, "e") && len(w) > 2 {
			return w[:len(w)-1] + "ed"
		}
		return w + "ed"
	default:
		return w
	}
}

func (g *Generator) sentence(topic []string, purity float64, minW, maxW int) string {
	n := minW + g.rng.Intn(maxW-minW+1)
	words := make([]string, 0, n)
	for i := 0; i < n; i++ {
		var w string
		if len(topic) > 0 && g.rng.Float64() < purity {
			w = g.topicWord(topic)
		} else {
			w = g.zipfWord()
		}
		words = append(words, variant(w, g.rng))
		if len(words) >= 4 && g.rng.Intn(16) == 0 {
			words[len(words)-3] = g.topicWord(topic)
			words[len(words)-2] = g.topicWord(topic)
		}
	}
	return strings.Join(words, " ")
}

func (g *Generator) Doc(i int) GenDoc {
	topicIdx := g.rng.Intn(len(g.topics))
	topic := g.topics[topicIdx]
	purity := 0.15 + g.rng.Float64()*0.5

	titleWords := 4 + g.rng.Intn(6)
	titleParts := make([]string, 0, titleWords)
	for w := 0; w < titleWords; w++ {
		if g.rng.Float64() < purity+0.2 {
			titleParts = append(titleParts, variant(g.topicWord(topic), g.rng))
		} else {
			titleParts = append(titleParts, variant(g.zipfWord(), g.rng))
		}
	}

	bodySentences := 3 + g.rng.Intn(6)
	var b strings.Builder
	for s := 0; s < bodySentences; s++ {
		b.WriteString(g.sentence(topic, purity, 8, 22))
		b.WriteString(". ")
	}

	nTags := g.rng.Intn(3)
	tags := make([]string, 0, nTags)
	for k := 0; k < nTags; k++ {
		tags = append(tags, g.tagWords[g.rng.Intn(len(g.tagWords))])
	}

	return GenDoc{
		ID:       fmt.Sprintf("doc-%09d", i),
		Title:    strings.Join(titleParts, " "),
		Body:     b.String(),
		Tags:     tags,
		Category: fmt.Sprintf("cat%d", topicIdx%g.nCats),
		TopicIdx: topicIdx,
	}
}

func (g *Generator) ToIndexDoc(d GenDoc) *index.Document {
	return &index.Document{
		ExtID:  d.ID,
		Fields: map[string]string{"title": d.Title, "body": d.Body},
		Facets: map[string][]string{"category": {d.Category}, "tag": d.Tags},
	}
}

func (g *Generator) RandomTerm() string {
	return g.zipfWord()
}

func (g *Generator) RandomTopicPhrase(minLen int) string {
	topic := g.topics[g.rng.Intn(len(g.topics))]
	start := g.rng.Intn(len(topic) - minLen + 1)
	return strings.Join(topic[start:start+minLen], " ")
}

func (g *Generator) QueryTerm() string {
	if g.rng.Float64() < 0.55 {
		topic := g.topics[g.rng.Intn(len(g.topics))]
		return variant(topic[g.rng.Intn(len(topic))], g.rng)
	}
	return g.zipfWord()
}

type QueryCase struct {
	Kind string
	Text string
}

func (g *Generator) ScaleQueryMix(n int) []QueryCase {
	cases := make([]QueryCase, 0, n)
	for i := 0; i < n; i++ {
		u := g.rng.Float64()
		switch {
		case u < 0.60:
			cases = append(cases, QueryCase{Kind: "term", Text: g.QueryTerm()})
		case u < 0.75:
			op := " AND "
			if g.rng.Intn(2) == 0 {
				op = " OR "
			}
			cases = append(cases, QueryCase{Kind: "bool", Text: g.QueryTerm() + op + g.QueryTerm()})
		case u < 0.85:
			cases = append(cases, QueryCase{Kind: "phrase", Text: "\"" + g.RandomTopicPhrase(2) + "\""})
		case u < 0.93:
			slop := 1 + g.rng.Intn(3)
			cases = append(cases, QueryCase{Kind: "prox", Text: fmt.Sprintf("\"%s\"~%d", g.RandomTopicPhrase(2), slop)})
		default:
			fld := "body"
			if g.rng.Intn(2) == 0 {
				fld = "title"
			}
			cases = append(cases, QueryCase{Kind: "field", Text: fld + ":" + g.QueryTerm()})
		}
	}
	return cases
}
