package assets

import (
	"bytes"
	"testing"
)

func TestPack(t *testing.T) {
	for _, f := range Manifest() {
		t.Run(f.Name, func(t *testing.T) {
			t.Parallel()
			b, ok := Lookup(f.Name)
			again, _ := Lookup(f.Name)
			if !ok || len(b) < 1000 || &b[0] != &again[0] {
				t.Fatal("invalid cache")
			}
			if f.Name == "katex.min.css" && bytes.Contains(b, []byte("url(fonts/")) {
				t.Fatal("external fonts")
			}
		})
	}
	if _, ok := Lookup("../chart.min.js"); ok {
		t.Fatal("path escape")
	}
}
func TestLookupHit(t *testing.T) {
	if n := testing.AllocsPerRun(100, func() { Lookup("ui.css") }); n != 0 {
		t.Fatalf("%v allocations", n)
	}
}
