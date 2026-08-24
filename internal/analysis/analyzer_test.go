package analysis

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestTokenize(t *testing.T) {
	got := Tokenize("Hello, world! It's a co-op test 42 times.")
	want := []string{"hello", "world", "it", "s", "a", "co", "op", "test", "42", "times"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

func TestTokenizeUnicode(t *testing.T) {
	got := Tokenize("Über café naïve")
	for _, w := range got {
		if w != "über" && w != "café" && w != "naïve" {
			t.Fatalf("unexpected token %q", w)
		}
	}
}

func TestPorterVectors(t *testing.T) {
	cases := [][2]string{
		{"caresses", "caress"}, {"ponies", "poni"}, {"ties", "ti"},
		{"cats", "cat"}, {"feed", "feed"}, {"agreed", "agre"},
		{"plastered", "plaster"}, {"bled", "bled"}, {"motoring", "motor"},
		{"sing", "sing"}, {"conflated", "conflat"}, {"troubled", "troubl"},
		{"sized", "size"}, {"hopping", "hop"}, {"tanned", "tan"},
		{"falling", "fall"}, {"hissing", "hiss"}, {"fizzed", "fizz"},
		{"failing", "fail"}, {"filing", "file"}, {"happy", "happi"},
		{"sky", "sky"}, {"relational", "relat"}, {"conditional", "condit"},
		{"rational", "ration"}, {"hesitanci", "hesit"}, {"digitizer", "digit"},
		{"radicalli", "radic"}, {"differentli", "differ"}, {"vileli", "vile"},
		{"analogousli", "analog"}, {"vietnamization", "vietnam"},
		{"predication", "predic"}, {"operator", "oper"}, {"feudalism", "feudal"},
		{"decisiveness", "decis"}, {"hopefulness", "hope"}, {"callousness", "callous"},
		{"formaliti", "formal"}, {"sensitiviti", "sensit"},
		{"sensibiliti", "sensibl"}, {"triplicate", "triplic"},
		{"formative", "form"}, {"formalize", "formal"}, {"electriciti", "electr"},
		{"electrical", "electr"}, {"hopeful", "hope"}, {"goodness", "good"},
		{"revival", "reviv"}, {"allowance", "allow"}, {"inference", "infer"},
		{"airliner", "airlin"}, {"gyroscopic", "gyroscop"}, {"adjustable", "adjust"},
		{"defensible", "defens"}, {"irritant", "irrit"}, {"replacement", "replac"},
		{"adjustment", "adjust"}, {"dependent", "depend"}, {"adoption", "adopt"},
		{"communism", "commun"}, {"activate", "activ"}, {"angulariti", "angular"},
		{"homologous", "homolog"}, {"effective", "effect"}, {"bowdlerize", "bowdler"},
		{"probate", "probat"}, {"rate", "rate"}, {"cease", "ceas"},
		{"controll", "control"}, {"roll", "roll"}, {"generalization", "gener"},
		{"oscillators", "oscil"}, {"running", "run"}, {"argument", "argument"},
	}
	for _, c := range cases {
		if got := Stem(c[0]); got != c[1] {
			t.Errorf("Stem(%q) = %q, want %q", c[0], got, c[1])
		}
	}
}

func TestPorterOfficialCorpus(t *testing.T) {
	voc := readLines(t, "testdata/voc.txt")
	out := readLines(t, "testdata/output.txt")
	if len(voc) != len(out) {
		t.Fatalf("corpus size mismatch %d vs %d", len(voc), len(out))
	}
	bad := 0
	for i := range voc {
		got := Stem(voc[i])
		if got != out[i] {
			if bad < 20 {
				t.Errorf("Stem(%q) = %q, want %q", voc[i], got, out[i])
			}
			bad++
		}
	}
	if bad > 0 {
		t.Fatalf("%d/%d mismatches against official Porter corpus", bad, len(voc))
	}
}

func readLines(t *testing.T, path string) []string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimRight(string(data), "\n"), "\n")
	return lines
}

func TestAnalyzerPositionsAndStopwords(t *testing.T) {
	a := NewAnalyzer(FieldConfig{Stem: true})
	toks := a.Analyze("The quick foxes are running")
	var terms []string
	for _, tk := range toks {
		terms = append(terms, tk.Term)
	}
	want := []string{"the", "quick", "fox", "ar", "run"}
	if !reflect.DeepEqual(terms, want) {
		t.Fatalf("got %v want %v", terms, want)
	}
	last := -1
	for i, tk := range toks {
		if tk.Pos <= last {
			t.Fatalf("positions not increasing at %d", i)
		}
		last = tk.Pos
	}

	drop := NewAnalyzer(FieldConfig{Stem: true, DropStopwords: true})
	toks = drop.Analyze("The quick foxes are running")
	if len(toks) != 3 || toks[0].Term != "quick" || toks[0].Pos != 1 ||
		toks[1].Term != "fox" || toks[1].Pos != 2 ||
		toks[2].Term != "run" || toks[2].Pos != 4 {
		t.Fatalf("drop-stopword analysis wrong: %+v", toks)
	}
}
