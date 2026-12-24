package preferences

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRestartAndFailedSave(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs.json")
	events := make(chan func(), 12)
	post := func(fn func()) { events <- fn }
	p := Open(path, post)
	v := p.Value
	if v.Appearance != "system" || v.Accent != 0 || !v.Stream || !v.ShowTools {
		t.Fatal("wrong first launch defaults")
	}
	v.Locale = "zh-Hans"
	v.Accent = 3
	p.Set(v)
	v.Stream = false
	v.ShowTools = false
	p.Set(v)
	p.Close()
	for len(events) > 0 {
		(<-events)()
	}
	p = Open(path, post)
	defer p.Close()
	if p.Value != v {
		t.Fatalf("restart: %+v", p.Value)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	next := v
	next.Appearance = "dark"
	p.Set(next)
	(<-events)()
	if p.Value != v || p.Error == nil {
		t.Fatal("failed write did not roll back")
	}
}
