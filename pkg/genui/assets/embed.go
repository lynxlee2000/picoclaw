// Package assets serves the offline canvas runtime. Returned bytes are read-only.
package assets

import (
	"bytes"
	"compress/gzip"
	"embed"
	"io"
	"slices"
	"sync"
)

//go:embed *.gz
var packed embed.FS

type File struct{ ID, Name, MIME string }

const js = "application/javascript"
const css = "text/css; charset=utf-8"

var manifest = []File{
	{"ui", "ui.css", css}, {"lucide", "lucide-mini.js", js}, {"chart", "chart.min.js", js},
	{"katex", "katex.min.css", css}, {"katex", "katex.min.js", js}, {"mermaid", "mermaid.min.js", js}, {"d3", "d3-mini.min.js", js},
}

func Manifest() []File { return slices.Clone(manifest) }

var cache = func() map[string]func() []byte {
	entries := make(map[string]func() []byte, len(manifest))
	for _, f := range manifest {
		entries[f.Name] = sync.OnceValue(func() []byte { return unpack(f.Name) })
	}
	return entries
}()

func Lookup(name string) ([]byte, bool) {
	load := cache[name]
	if load == nil {
		return nil, false
	}
	data := load()
	return data, data != nil
}

func unpack(name string) []byte {
	b, err := packed.ReadFile(name + ".gz")
	if err != nil {
		return nil
	}
	r, err := gzip.NewReader(bytes.NewReader(b))
	if err != nil {
		return nil
	}
	defer r.Close()
	data, err := io.ReadAll(r)
	if err != nil {
		return nil
	}
	return data
}
