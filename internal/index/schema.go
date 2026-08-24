package index

import (
	"fts/internal/analysis"
)

type FieldID uint8

type FieldSpec struct {
	Name     string
	Weight   float64
	Analyzer *analysis.Analyzer
}

type Schema struct {
	Fields        []FieldSpec
	DefaultFields []FieldID
	byName        map[string]FieldID
}

func NewSchema(fields []FieldSpec, defaultNames []string) *Schema {
	s := &Schema{Fields: fields, byName: make(map[string]FieldID, len(fields))}
	for i := range fields {
		s.byName[fields[i].Name] = FieldID(i)
	}
	for _, n := range defaultNames {
		if id, ok := s.byName[n]; ok {
			s.DefaultFields = append(s.DefaultFields, id)
		}
	}
	return s
}

func (s *Schema) Field(name string) (FieldID, bool) {
	id, ok := s.byName[name]
	return id, ok
}

func (s *Schema) NumFields() int { return len(s.Fields) }

type Document struct {
	ExtID  string
	Fields map[string]string
	Facets map[string][]string
}

const blockSize = 128

type BlockHdr struct {
	lastDoc uint32
	nDocs   uint16
	off     int32
	docLen  int32
	tfLen   int32
	posLen  int32
}

type TermEntry struct {
	blocks []BlockHdr
	df     uint32
}

func (te *TermEntry) Empty() bool { return te.df == 0 }

type postingRaw struct {
	doc uint32
	tf  uint32
	pos []uint32
}

type docLoc struct {
	seg *Segment
	doc uint32
}

type FacetData struct {
	offs []uint32
	vals []uint32
}

func (fd *FacetData) Of(doc uint32) []uint32 {
	if doc+1 >= uint32(len(fd.offs)) {
		return nil
	}
	return fd.vals[fd.offs[doc]:fd.offs[doc+1]]
}

type SegmentMeta struct {
	NumDocs          uint64
	SumFieldLens     []uint64
	BytesPostings    int64
	BytesRawEstimate int64
}
