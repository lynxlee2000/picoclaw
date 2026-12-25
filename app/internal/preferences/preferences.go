// Package preferences owns device-local presentation and input preferences.
// The value is shared by native windows, never sent to a Gateway.
package preferences

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"slices"
	"sync"

	"github.com/sipeed/picoclaw/pkg/fileutil"
)

type Value struct {
	Version             int      `json:"version"`
	Locale              string   `json:"locale"`
	Appearance          string   `json:"appearance"`
	Accent              int      `json:"accent"`
	CloseToTray         bool     `json:"close_to_tray"`
	ModifierSend        bool     `json:"modifier_send"`
	Stream              bool     `json:"stream"`
	ShowTools           bool     `json:"show_tools"`
	OnboardingCompleted bool     `json:"onboarding_completed,omitempty"`
	FavoriteModels      []string `json:"favorite_models,omitempty"`
}

func Defaults() Value { return Value{Version: 1, Appearance: "system", Stream: true, ShowTools: true} }

func validLocale(s string) bool {
	return s == "" || s == "en" || s == "zh-Hans"
}

func validAppearance(s string) bool {
	return s == "system" || s == "light" || s == "dark"
}

func (v Value) valid() bool {
	return v.Version == 1 && v.Accent >= 0 && v.Accent < 6 && validLocale(v.Locale) && validAppearance(v.Appearance)
}

func cloneValue(v Value) Value {
	v.FavoriteModels = slices.Clone(v.FavoriteModels)
	return v
}

func parseLenient(data []byte) (Value, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil || raw == nil {
		return Defaults(), errors.New("invalid preferences")
	}
	v := Defaults()
	if b, ok := raw["version"]; ok {
		var ver int
		if json.Unmarshal(b, &ver) == nil && ver == 1 {
			v.Version = ver
		}
	}
	if b, ok := raw["locale"]; ok {
		var s string
		if json.Unmarshal(b, &s) == nil && validLocale(s) {
			v.Locale = s
		}
	}
	if b, ok := raw["appearance"]; ok {
		var s string
		if json.Unmarshal(b, &s) == nil && validAppearance(s) {
			v.Appearance = s
		}
	}
	if b, ok := raw["accent"]; ok {
		var n int
		if json.Unmarshal(b, &n) == nil && n >= 0 && n < 6 {
			v.Accent = n
		}
	}
	if b, ok := raw["close_to_tray"]; ok {
		var flag bool
		if json.Unmarshal(b, &flag) == nil {
			v.CloseToTray = flag
		}
	}
	if b, ok := raw["modifier_send"]; ok {
		var flag bool
		if json.Unmarshal(b, &flag) == nil {
			v.ModifierSend = flag
		}
	}
	if b, ok := raw["stream"]; ok {
		var flag bool
		if json.Unmarshal(b, &flag) == nil {
			v.Stream = flag
		}
	}
	if b, ok := raw["show_tools"]; ok {
		var flag bool
		if json.Unmarshal(b, &flag) == nil {
			v.ShowTools = flag
		}
	}
	if b, ok := raw["onboarding_completed"]; ok {
		var flag bool
		if json.Unmarshal(b, &flag) == nil {
			v.OnboardingCompleted = flag
		}
	}
	if b, ok := raw["favorite_models"]; ok {
		var favs []string
		if json.Unmarshal(b, &favs) == nil {
			v.FavoriteModels = slices.Clone(favs)
		}
	}
	return v, nil
}

func backupCorrupt(path string) {
	if path == "" {
		return
	}
	corruptPath := path + ".corrupt"
	_ = os.Remove(corruptPath)
	_ = os.Rename(path, corruptPath)
}

type edit struct {
	n     uint64
	value Value
}

type Preferences struct {
	mu      sync.Mutex
	Value   Value
	Error   error
	Changed func(Value)
	pending chan edit
	done    chan struct{}
	closed  bool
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
			v, parseErr := parseLenient(b)
			if parseErr != nil {
				backupCorrupt(path)
				readErr = parseErr
			} else {
				initial = v
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			readErr = err
		}
	}
	initial = cloneValue(initial)
	p := &Preferences{Value: initial, Error: readErr}
	if path == "" {
		return p
	}
	pending := make(chan edit, 1)
	done := make(chan struct{})
	p.pending = pending
	p.done = done
	go func() {
		defer close(done)
		last := cloneValue(initial)
		for e := range pending {
			b, err := json.MarshalIndent(e.value, "", "  ")
			if err == nil {
				err = fileutil.WriteFileAtomic(path, b, 0600)
			}
			if err == nil {
				last = cloneValue(e.value)
				p.mu.Lock()
				needNotify := p.serial == e.n && p.Error != nil
				p.mu.Unlock()
				if !needNotify {
					continue
				}
			}
			saved := cloneValue(last)
			apply := func() {
				p.mu.Lock()
				if p.serial != e.n {
					p.mu.Unlock()
					return
				}
				prevErr := p.Error
				p.Error = err
				rolledBack := false
				if err != nil {
					p.Value = cloneValue(saved)
					rolledBack = true
				}
				val := cloneValue(p.Value)
				changed := p.Changed
				p.mu.Unlock()
				if changed != nil && (rolledBack || (prevErr != nil) != (err != nil)) {
					changed(val)
				}
			}
			if dispatch != nil {
				dispatch(apply)
			} else {
				apply()
			}
		}
	}()
	return p
}

func (p *Preferences) Set(next Value) {
	if p == nil {
		return
	}
	next = cloneValue(next)
	if !next.valid() {
		return
	}
	p.mu.Lock()
	if reflect.DeepEqual(next, p.Value) {
		p.mu.Unlock()
		return
	}
	p.Value = cloneValue(next)
	p.serial++
	p.Error = nil
	if p.pending != nil && !p.closed {
		// A pending edit contains the entire current value, so fast successive
		// changes can be coalesced without losing unrelated controls.
		select {
		case <-p.pending:
		default:
		}
		p.pending <- edit{p.serial, cloneValue(next)}
	}
	changed := p.Changed
	p.mu.Unlock()
	if changed != nil {
		changed(cloneValue(next))
	}
}

// ToggleFavoriteModel adds or removes id from FavoriteModels while preserving
// insertion order (used for ⌘1..⌘4 quick shortcuts).
func (p *Preferences) ToggleFavoriteModel(id string) {
	if p == nil || id == "" {
		return
	}
	p.mu.Lock()
	next := cloneValue(p.Value)
	p.mu.Unlock()
	if i := slices.Index(next.FavoriteModels, id); i >= 0 {
		next.FavoriteModels = slices.Delete(next.FavoriteModels, i, i+1)
	} else {
		next.FavoriteModels = append(next.FavoriteModels, id)
	}
	p.Set(next)
}

func (p *Preferences) Close() {
	if p == nil {
		return
	}
	p.mu.Lock()
	if p.closed || p.pending == nil {
		p.closed = true
		p.mu.Unlock()
		return
	}
	p.closed = true
	pending := p.pending
	done := p.done
	p.pending = nil
	close(pending)
	p.mu.Unlock()
	<-done
}
