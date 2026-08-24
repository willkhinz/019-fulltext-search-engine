package compress

import (
	"math/rand"
	"testing"
)

func TestVarintRoundtrip(t *testing.T) {
	vals := []uint32{0, 1, 127, 128, 129, 16383, 16384, 1<<21 - 1, 1 << 21, 1<<28 - 1, 1 << 28, 0xffffffff}
	var buf []byte
	for _, v := range vals {
		buf = PutVarint(buf, v)
	}
	pos := 0
	for _, want := range vals {
		got, np := GetVarint(buf, pos)
		if got != want {
			t.Fatalf("got %d want %d", got, want)
		}
		pos = np
	}
	if pos != len(buf) {
		t.Fatalf("trailing bytes: %d/%d", pos, len(buf))
	}
}

func TestEncoderDelta(t *testing.T) {
	e := NewEncoder(16)
	last := e.WriteDeltaSorted(100, []uint32{105, 200, 203})
	if last != 203 {
		t.Fatal("bad last")
	}
	got := DecodeAll(e.Bytes(), 3)
	want := []uint32{5, 95, 3}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("got %v want %v", got, want)
		}
	}
}

func BenchmarkEncode(b *testing.B) {
	rng := rand.New(rand.NewSource(42))
	deltas := make([]uint32, 1024)
	v := uint32(0)
	for i := range deltas {
		v += uint32(1 + rng.Intn(8))
		deltas[i] = v
	}
	dst := make([]byte, 0, 8192)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		dst = dst[:0]
		prev := uint32(0)
		for _, d := range deltas {
			dst = PutVarint(dst, d-prev)
			prev = d
		}
	}
}

func BenchmarkDecode(b *testing.B) {
	rng := rand.New(rand.NewSource(42))
	src := make([]byte, 0, 8192)
	v := uint32(0)
	var lens []uint32
	for i := 0; i < 1024; i++ {
		v += uint32(1 + rng.Intn(8))
		src = PutVarint(src, v)
		lens = append(lens, v)
	}
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		pos := 0
		sink := uint32(0)
		for j := 0; j < 1024; j++ {
			x, np := GetVarint(src, pos)
			sink += x
			pos = np
		}
		if sink == 0 {
			b.Fatal("impossible")
		}
	}
}
