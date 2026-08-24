package bench

import (
	"fts/internal/analysis"
	"fts/internal/index"
)

func makeBenchSchema() *index.Schema {
	stem := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	title := analysis.NewAnalyzer(analysis.FieldConfig{Stem: true})
	return index.NewSchema([]index.FieldSpec{
		{Name: "title", Weight: 1.0, Analyzer: title},
		{Name: "body", Weight: 1.0, Analyzer: stem},
	}, []string{"title", "body"})
}

func mustField(schema *index.Schema, name string) index.FieldID {
	f, ok := schema.Field(name)
	if !ok {
		panic("missing field " + name)
	}
	return f
}

func MakeBenchSchema() *index.Schema { return makeBenchSchema() }
