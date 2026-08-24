package bench

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

type CranDoc struct {
	ID    int
	Title string
	Body  string
}

type QRel struct {
	QueryID int
	DocID   int
	Grade   int
}

type Cranfield struct {
	Docs         []CranDoc
	Queries      map[int]string
	QueryIDs     []int
	QRels        []QRel
	queryOrdinal int
}

func LoadCranfield(dir string) (*Cranfield, error) {
	c := &Cranfield{Queries: map[int]string{}}
	docs, err := loadCranDocs(dir + "/cran.all.1400")
	if err != nil {
		return nil, err
	}
	c.Docs = docs
	if err := loadCranQueries(dir+"/cran.qry", c); err != nil {
		return nil, err
	}
	if err := loadQrels(dir+"/cranqrel", c); err != nil {
		return nil, err
	}
	return c, nil
}

func loadCranDocs(path string) ([]CranDoc, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var docs []CranDoc
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	cur := CranDoc{ID: -1}
	section := byte(0)
	flush := func() {
		if cur.ID > 0 {
			docs = append(docs, cur)
		}
	}
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, ".") {
			marker := line[1]
			switch marker {
			case 'I':
				flush()
				id, _ := strconv.Atoi(strings.TrimSpace(line[2:]))
				cur = CranDoc{ID: id}
				section = 'I'
			case 'T', 'A', 'B', 'W':
				section = marker
			}
			continue
		}
		switch section {
		case 'T':
			cur.Title += " " + line
		case 'W':
			cur.Body += " " + line
		}
	}
	if err := sc.Err(); err != nil {
		return nil, err
	}
	flush()
	return docs, nil
}

func loadCranQueries(path string, c *Cranfield) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	qid := -1
	var text strings.Builder
	inText := false
	flushQ := func() {
		if qid > 0 && strings.TrimSpace(text.String()) != "" {
			c.Queries[qid] = strings.TrimSpace(text.String())
			c.QueryIDs = append(c.QueryIDs, qid)
		}
		text.Reset()
	}
	for sc.Scan() {
		line := strings.TrimRight(sc.Text(), "\r")
		if strings.HasPrefix(line, ".I") {
			flushQ()
			c.queryOrdinal++
			qid = c.queryOrdinal
			inText = false
			continue
		}
		if strings.HasPrefix(line, ".W") {
			inText = true
			continue
		}
		if strings.HasPrefix(line, ".") {
			inText = false
			continue
		}
		if inText {
			text.WriteString(" ")
			text.WriteString(line)
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	flushQ()
	return nil
}

func loadQrels(path string, c *Cranfield) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		q, e1 := strconv.Atoi(fields[0])
		d, e2 := strconv.Atoi(fields[1])
		g, e3 := strconv.Atoi(fields[2])
		if e1 != nil || e2 != nil || e3 != nil {
			continue
		}
		c.QRels = append(c.QRels, QRel{QueryID: q, DocID: d, Grade: g})
	}
	return sc.Err()
}

func (c *Cranfield) JudgmentsByQuery() map[int]map[int]int {
	out := map[int]map[int]int{}
	for _, qr := range c.QRels {
		m, ok := out[qr.QueryID]
		if !ok {
			m = map[int]int{}
			out[qr.QueryID] = m
		}
		m[qr.DocID] = qr.Grade
	}
	return out
}

func GainFromCranCode(code int) int {
	switch code {
	case 1:
		return 3
	case 2:
		return 2
	case 3:
		return 1
	default:
		return 0
	}
}

func IsRelevantCranCode(code int) bool { return code >= 1 && code <= 3 }

var _ = fmt.Sprintf
