// Package preferences owns device-local presentation and input preferences.
// The value is shared by native windows, never sent to a Gateway.
package preferences

import (
	"encoding/json"
	"errors"
	"os"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

type Value struct {
	Version      int    `json:"version"`
	Locale       string `json:"locale"`
	Appearance   string `json:"appearance"`
	Accent       int    `json:"accent"`
	CloseToTray  bool   `json:"close_to_tray"`
	ModifierSend bool   `json:"modifier_send"`
	Stream       bool   `json:"stream"`
	ShowTools    bool   `json:"show_tools"`
}

func Defaults() Value { return Value{Version: 1, Appearance: "system", Stream: true, ShowTools: true} }
func (v Value) valid() bool {
	return v.Version == 1 && v.Accent >= 0 && v.Accent < 6 && (v.Locale == "" || v.Locale == "en" || v.Locale == "zh-Hans") && (v.Appearance == "system" || v.Appearance == "light" || v.Appearance == "dark")
}

type edit struct {
	n     uint64
	value Value
}
type Preferences struct {
	Value   Value
	Error   error
	Changed func(Value)
	pending chan edit
	done    chan struct{}
	serial  uint64
}

// Open reads synchronously before the first frame. All subsequent disk writes
// run on one worker. dispatch posts completions in order on the UI thread.
func Open(path string, dispatch func(func())) *Preferences {
	initial := Defaults()
	var readErr error
	if path != "" {
		b, err := os.ReadFile(path)
		if err == nil {
			var v Value
			if json.Unmarshal(b, &v) == nil && v.valid() {
				initial = v
			} else {
				readErr = errors.New("invalid preferences")
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			readErr = err
		}
	}
	p := &Preferences{Value: initial, Error: readErr}
	if path == "" {
		return p
	}
	p.pending = make(chan edit, 1)
	p.done = make(chan struct{})
	go func() {
		defer close(p.done)
		last := initial
		for e := range p.pending {
			b, err := json.MarshalIndent(e.value, "", "  ")
			if err == nil {
				err = fileutil.WriteFileAtomic(path, b, 0600)
			}
			if err == nil {
				last = e.value
			}
			saved := last
			dispatch(func() {
				if p.serial != e.n {
					return
				}
				p.Error = err
				if err != nil {
					p.Value = saved
				}
				if p.Changed != nil {
					p.Changed(p.Value)
				}
			})
		}
	}()
	return p
}

func (p *Preferences) Set(next Value) {
	if !next.valid() || next == p.Value {
		return
	}
	p.Value = next
	p.serial++
	p.Error = nil
	if p.pending != nil {
		// A pending edit contains the entire current value, so fast successive
		// changes can be coalesced without losing unrelated controls.
		select {
		case <-p.pending:
		default:
		}
		p.pending <- edit{p.serial, next}
	}
	if p.Changed != nil {
		p.Changed(next)
	}
}
func (p *Preferences) Close() {
	if p.pending != nil {
		close(p.pending)
		<-p.done
		p.pending = nil
	}
}
