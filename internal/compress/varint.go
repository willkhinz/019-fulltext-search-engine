package compress

func PutVarint(dst []byte, v uint32) []byte {
	for v >= 0x80 {
		dst = append(dst, byte(v)|0x80)
		v >>= 7
	}
	return append(dst, byte(v))
}

func GetVarint(src []byte, pos int) (uint32, int) {
	var v uint32
	var shift uint
	for {
		b := src[pos]
		pos++
		v |= uint32(b&0x7f) << shift
		if b < 0x80 {
			return v, pos
		}
		shift += 7
	}
}

func VarintLen(v uint32) int {
	n := 1
	for v >= 0x80 {
		v >>= 7
		n++
	}
	return n
}

type Encoder struct {
	buf []byte
}

func NewEncoder(capacity int) *Encoder {
	return &Encoder{buf: make([]byte, 0, capacity)}
}

func (e *Encoder) Reset() {
	e.buf = e.buf[:0]
}

func (e *Encoder) Bytes() []byte {
	return e.buf
}

func (e *Encoder) WriteUint(v uint32) {
	e.buf = PutVarint(e.buf, v)
}

func (e *Encoder) WriteDeltaSorted(prev uint32, vals []uint32) uint32 {
	for _, v := range vals {
		e.buf = PutVarint(e.buf, v-prev)
		prev = v
	}
	return prev
}

func (e *Encoder) WriteRaw(vals []uint32) {
	for _, v := range vals {
		e.buf = PutVarint(e.buf, v)
	}
}

func DecodeAll(src []byte, n int) []uint32 {
	out := make([]uint32, n)
	pos := 0
	for i := 0; i < n; i++ {
		var v uint32
		var shift uint
		for {
			b := src[pos]
			pos++
			v |= uint32(b&0x7f) << shift
			if b < 0x80 {
				break
			}
			shift += 7
		}
		out[i] = v
	}
	return out
}
