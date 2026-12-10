package render3d

import (
	"bytes"
	"testing"
)

func BenchmarkEncode(b *testing.B) {
	m := benchKnot()
	b.ReportAllocs()
	for b.Loop() {
		if err := Encode(&bytes.Buffer{}, m); err != nil {
			b.Fatal(err)
		}
	}
}
