package analysis

import "unicode"

type Token struct {
	Term string
	Pos  int
}

const maxTokenLen = 64

func Tokenize(text string) []string {
	return Tokens(text)
}

func Tokens(text string) []string {
	toks := make([]string, 0, len(text)/6+1)
	start := -1
	for i, r := range text {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if start < 0 {
				start = i
			}
		} else {
			if start >= 0 {
				toks = append(toks, normalizeWord(text[start:i]))
				start = -1
			}
		}
	}
	if start >= 0 {
		toks = append(toks, normalizeWord(text[start:]))
	}
	out := toks[:0]
	for _, t := range toks {
		if t != "" && len(t) <= maxTokenLen {
			out = append(out, t)
		}
	}
	return out
}

func normalizeWord(w string) string {
	if isASCII(w) {
		dirty := false
		for i := 0; i < len(w); i++ {
			c := w[i]
			if c >= 'A' && c <= 'Z' {
				dirty = true
				break
			}
		}
		if !dirty {
			return w
		}
		b := []byte(w)
		for i := 0; i < len(b); i++ {
			if b[i] >= 'A' && b[i] <= 'Z' {
				b[i] += 'a' - 'A'
			}
		}
		return string(b)
	}
	rs := []rune(w)
	for i, r := range rs {
		rs[i] = unicode.ToLower(r)
	}
	return string(rs)
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8RuneSelf {
			return false
		}
	}
	return true
}

const utf8RuneSelf = 0x80
