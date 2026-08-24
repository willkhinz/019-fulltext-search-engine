package analysis

import "strings"

type porter struct {
	b []byte
	k int
	j int
}

func Stem(word string) string {
	if len(word) <= 2 {
		return word
	}
	p := &porter{b: []byte(strings.ToLower(word)), k: len(word) - 1}
	p.step1ab()
	p.step1c()
	p.step2()
	p.step3()
	p.step4()
	p.step5()
	return string(p.b[:p.k+1])
}

func (p *porter) cons(i int) bool {
	switch p.b[i] {
	case 'a', 'e', 'i', 'o', 'u':
		return false
	case 'y':
		if i == 0 {
			return true
		}
		return !p.cons(i - 1)
	}
	return true
}

func (p *porter) m() int {
	n := 0
	i := 0
	for i <= p.j {
		if !p.cons(i) {
			break
		}
		i++
	}
	if i > p.j {
		return 0
	}
	i++
	for {
		for i <= p.j {
			if p.cons(i) {
				break
			}
			i++
		}
		if i > p.j {
			return n
		}
		n++
		i++
		for i <= p.j {
			if !p.cons(i) {
				break
			}
			i++
		}
		if i > p.j {
			return n
		}
		i++
	}
}

func (p *porter) vowelInStem() bool {
	for i := 0; i <= p.j; i++ {
		if !p.cons(i) {
			return true
		}
	}
	return false
}

func (p *porter) doubleC(j int) bool {
	if j < 1 {
		return false
	}
	if p.b[j] != p.b[j-1] {
		return false
	}
	return p.cons(j)
}

func (p *porter) cvc(i int) bool {
	if i < 2 || !p.cons(i) || p.cons(i-1) || !p.cons(i-2) {
		return false
	}
	switch p.b[i] {
	case 'w', 'x', 'y':
		return false
	}
	return true
}

func (p *porter) ends(s string) bool {
	l := len(s)
	if l > p.k+1 {
		return false
	}
	if string(p.b[p.k-l+1:p.k+1]) != s {
		return false
	}
	p.j = p.k - l
	return true
}

func (p *porter) setTo(s string) {
	l := len(s)
	copy(p.b[p.j+1:], []byte(s)[:min(l, len(p.b)-p.j-1)])
	p.k = p.j + l
}

func (p *porter) r(s string) {
	if p.m() > 0 {
		p.setTo(s)
	}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func (p *porter) step1ab() {
	if p.b[p.k] == 's' {
		switch {
		case p.ends("sses"):
			p.k -= 2
		case p.ends("ies"):
			p.setTo("i")
		case p.b[p.k-1] != 's':
			p.k--
		default:
			return
		}
	}
	if p.ends("eed") {
		if p.m() > 0 {
			p.k--
		}
	} else if (p.ends("ed") || p.ends("ing")) && p.vowelInStem() {
		p.k = p.j
		switch {
		case p.ends("at"):
			p.setTo("ate")
		case p.ends("bl"):
			p.setTo("ble")
		case p.ends("iz"):
			p.setTo("ize")
		case p.doubleC(p.k):
			p.k--
			switch p.b[p.k] {
			case 'l', 's', 'z':
				p.k++
			}
		case p.m() == 1 && p.cvc(p.k):
			p.setTo("e")
		}
	}
}

func (p *porter) step1c() {
	if p.ends("y") && p.vowelInStem() {
		p.b[p.k] = 'i'
	}
}

func (p *porter) step2() {
	if p.k < 3 {
		return
	}
	switch p.b[p.k-1] {
	case 'a':
		switch {
		case p.ends("ational"):
			p.r("ate")
		case p.ends("tional"):
			p.r("tion")
		}
	case 'c':
		switch {
		case p.ends("enci"):
			p.r("ence")
		case p.ends("anci"):
			p.r("ance")
		}
	case 'e':
		if p.ends("izer") {
			p.r("ize")
		}
	case 'l':
		switch {
		case p.ends("bli"):
			p.r("ble")
		case p.ends("alli"):
			p.r("al")
		case p.ends("entli"):
			p.r("ent")
		case p.ends("eli"):
			p.r("e")
		case p.ends("ousli"):
			p.r("ous")
		}
	case 'o':
		switch {
		case p.ends("ization"):
			p.r("ize")
		case p.ends("ation"):
			p.r("ate")
		case p.ends("ator"):
			p.r("ate")
		}
	case 's':
		switch {
		case p.ends("alism"):
			p.r("al")
		case p.ends("iveness"):
			p.r("ive")
		case p.ends("fulness"):
			p.r("ful")
		case p.ends("ousness"):
			p.r("ous")
		}
	case 't':
		switch {
		case p.ends("aliti"):
			p.r("al")
		case p.ends("iviti"):
			p.r("ive")
		case p.ends("biliti"):
			p.r("ble")
		}
	case 'g':
		if p.ends("logi") {
			p.r("log")
		}
	}
}

func (p *porter) step3() {
	switch p.b[p.k] {
	case 'e':
		switch {
		case p.ends("icate"):
			p.r("ic")
		case p.ends("ative"):
			p.r("")
		case p.ends("alize"):
			p.r("al")
		}
	case 'i':
		switch {
		case p.ends("iciti"):
			p.r("ic")
		}
	case 'l':
		switch {
		case p.ends("ical"):
			p.r("ic")
		case p.ends("ful"):
			p.r("")
		}
	case 's':
		if p.ends("ness") {
			p.r("")
		}
	}
}

var step4suffixes = []string{
	"al", "ance", "ence", "er", "ic", "able", "ible", "ant", "ement",
	"ment", "ent", "ion", "ou", "ism", "ate", "iti", "ous", "ive", "ize",
}

func (p *porter) step4() {
	if p.k < 2 {
		return
	}
	for _, s := range step4suffixes {
		if !p.ends(s) {
			continue
		}
		if s == "ion" {
			if p.j >= 0 && (p.b[p.j] == 's' || p.b[p.j] == 't') {
				if p.m() > 1 {
					p.k = p.j
				}
			}
			return
		}
		if p.m() > 1 {
			p.k = p.j
		}
		return
	}
}

func (p *porter) step5() {
	p.j = p.k
	if p.b[p.k] == 'e' {
		a := p.m()
		if a > 1 || (a == 1 && !p.cvc(p.k-1)) {
			p.k--
		}
	}
	if p.b[p.k] == 'l' && p.doubleC(p.k) && p.m() > 1 {
		p.k--
	}
}
