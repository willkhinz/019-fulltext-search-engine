package analysis

type FieldConfig struct {
	Stem          bool
	DropStopwords bool
}

type Analyzer struct {
	cfg FieldConfig
}

func NewAnalyzer(cfg FieldConfig) *Analyzer {
	return &Analyzer{cfg: cfg}
}

func (a *Analyzer) Analyze(text string) []Token {
	raw := Tokens(text)
	out := make([]Token, 0, len(raw))
	for pos, w := range raw {
		if a.cfg.DropStopwords && IsStopWord(w) {
			continue
		}
		t := w
		if a.cfg.Stem {
			t = Stem(w)
		}
		out = append(out, Token{Term: t, Pos: pos})
	}
	return out
}
