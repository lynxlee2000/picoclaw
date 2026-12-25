package settings

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

type loginProbe struct {
	calls   int
	enabled bool
}

func (*loginProbe) TrayAvailable() bool               { return false }
func (*loginProbe) SetCloseToTray(bool)               {}
func (d *loginProbe) OpenAtLogin() bool               { d.calls++; return d.enabled }
func (d *loginProbe) SetOpenAtLogin(value bool) error { d.enabled = value; return nil }

func TestAppearanceDoesNotPollSystem(t *testing.T) {
	v, tt := fixtureView(1160, 760, false)
	d := &loginProbe{}
	v.Desktop = d
	v.LoginAvailable = true
	v.RefreshLogin()
	v.Open()
	tt.Frame()
	for i := 0; i < 5; i++ {
		tt.Move(60, 240+float32(i)*46)
		tt.Advance(250 * time.Millisecond)
	}
	if d.calls != 1 {
		t.Fatalf("queried the login item %d times while hovering", d.calls)
	}
	toggle, ok := tt.AccessByRole(ui.RoleSwitch, v.t("Startup"))
	if !ok {
		t.Fatal(tt.Texts())
	}
	tt.ClickAt(toggle.Bounds.X+10, toggle.Bounds.Y+10)
	tt.Frame()
	if !d.enabled || d.calls != 2 {
		t.Fatalf("toggle was not rechecked once: %+v", d)
	}
	d.enabled = false
	v.RefreshLogin()
	tt.Frame()
	if node, ok := tt.AccessByRole(ui.RoleSwitch, v.t("Startup")); !ok || node.Checked {
		t.Fatal("external login change was not reflected")
	}
}

func TestSettingsSwitchReusesCurrentGateway(t *testing.T) {
	local, _ := startSettingsGateway(t)
	s := store.NewAppStore(t.Context(), nil, local)
	defer s.Close()
	events := make(chan func(), 128)
	s.Dispatch = func(f func()) {
		select {
		case events <- f:
		case <-t.Context().Done():
		}
	}
	if res := <-s.ConnectLocal(); res.Err != nil {
		t.Fatal(res.Err)
	}
	v := New(s, nil)
	v.Open()
	defer v.Close()
	wait := func() {
		t.Helper()
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		for v.busy {
			select {
			case cb := <-events:
				cb()
			case <-timer.C:
				t.Fatal("settings request did not finish")
			}
		}
		if !v.loaded || v.problem != "" {
			t.Fatalf("load failed: %s", v.problem)
		}
	}
	v.show(Accounts)
	generation := v.generation
	v.show(Models)
	if v.generation != generation {
		t.Error("restarted an in-flight read for an identical model snapshot")
	}
	wait()
	v.show(Accounts)
	if v.busy || !v.loaded || len(v.data.Protocols) == 0 {
		t.Fatal("switching to providers refetched the same snapshot")
	}
	v.show(Skills)
	wait()
	v.DetailClosed()
	v.show(Skills)
	if !v.loaded || v.busy {
		t.Fatal("mobile back and reopen lost the skill list")
	}
	v.show(General)
	v.show(Models)
	if !v.loaded || v.busy {
		t.Fatal("reopening a recent page caused another load")
	}
	v.show(General)
	// Revisiting after the short reuse interval paints the last valid
	// snapshot while checking for changes.
	key := pages[Accounts].section
	cached := v.recent[key]
	cached.at = time.Now().Add(-2 * reuseFor)
	v.recent[key] = cached
	v.show(Accounts)
	if !v.loaded || !v.busy || len(v.data.Protocols) == 0 {
		t.Fatal("refresh blanked a previously loaded page")
	}
	generation = v.generation
	v.show(Models)
	if v.generation != generation || !v.loaded {
		t.Fatal("switch restarted a background refresh")
	}
	wait()
	v.patch(map[string]any{"voice": map[string]string{"provider": "local"}})
	if !v.writing || len(v.recent) != 0 {
		t.Fatal("the new write retained stale cached values")
	}
	v.show(Chat)
	if v.page != Chat {
		t.Error("local navigation stalled behind a gateway write")
	}
	v.show(Voice)
	if v.page != Voice || v.loaded || !v.writing {
		t.Error("the target page is not visible while the write finishes")
	}
	wait()
	if v.data.Audio.Settings.Provider != "local" {
		t.Fatal("new page read a pre-write snapshot")
	}
	v.show(Models)
	wait()
	v.show(General)
	snap := s.SettingsState()
	snap.Epoch++
	v.Sync(snap)
	v.show(Models)
	if v.loaded || !v.busy {
		t.Fatal("served a snapshot from before a configuration change")
	}
	wait()
	v.show(General)
	snap.CanManage = false
	v.Sync(snap)
	if len(v.recent) != 0 {
		t.Fatal("stale permissions retained across snapshots")
	}
	v.Sync(store.SettingsState{})
	v.show(Accounts)
	if v.loaded || len(v.data.Protocols) > 0 {
		t.Fatal("disconnected view retained account data")
	}
}

func TestSettingsLargeDirectory(t *testing.T) {
	v, tt := fixtureView(1160, 760, false)
	v.page, v.detail, v.loaded = Accounts, true, true
	v.data = fixtureData()
	a := protocol.AccountView{Configured: true, CanFetch: true, ModelCount: 500}
	a.ID, a.Name, a.APIBase = "qa", "Example", "https://api.openai.com/v1"
	v.data.Accounts = []protocol.AccountView{a}
	for i := range a.ModelCount {
		m := protocol.ModelView{}
		m.ID = fmt.Sprintf("item-%04d", i)
		m.ProviderID, m.Name, m.UpstreamID = a.ID, m.ID, m.ID
		v.data.Models = append(v.data.Models, m)
	}
	v.acceptSnapshot(v.data)
	tt.Frame()
	if !tt.HasText("item-0000") || tt.HasText("item-0499") {
		t.Fatal("off-screen controls were built on the first frame")
	}
	list := &v.lists[Accounts]
	list.ScrollToEnd()
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	last := v.t("Manage") + " item-0499"
	if row, ok := tt.AccessByRole(ui.RoleButton, last); !ok || row.Bounds.H == 0 {
		t.Fatalf("last result unavailable: %+v", row.Bounds)
	}
	before, _ := tt.AccessByRole(ui.RoleButton, last)
	v.show(Chat)
	tt.Frame()
	v.show(Accounts)
	tt.Frame()
	tt.Advance(300 * time.Millisecond)
	if after, ok := tt.AccessByRole(ui.RoleButton, last); !ok || after.Bounds != before.Bounds {
		t.Fatalf("reopening moved the last visible model: %+v -> %+v", before.Bounds, after.Bounds)
	}
	if err := tt.Click(last); err != nil {
		t.Fatal(err)
	}
	tt.Advance(300 * time.Millisecond)
	if v.form.id != "item-0499" {
		t.Fatalf("wrong model opened: %q", v.form.id)
	}
	v.closeEditor()
	tt.Frame()
	list.ScrollTo(0, ui.Start)
	tt.Frame()
	if err := tt.Click(v.t("FilterModels")); err != nil {
		t.Fatal(err)
	}
	tt.Type("item-0184")
	tt.Frame()
	tt.Advance(240 * time.Millisecond)
	if tt.HasText("item-0000") || !tt.HasText("item-0184") {
		t.Fatalf("bad filtered list: %v", tt.Texts())
	}
	if err := tt.Click(v.t("Manage") + " item-0184"); err != nil {
		t.Fatal(err)
	}
	if v.form.id != "item-0184" {
		t.Fatal("filtered result used the wrong ID")
	}
}

func TestCachedSettingsLifetimes(t *testing.T) {
	v, _ := fixtureView(1160, 760, false)
	d := fixtureData()
	d.ETag = "first"
	v.page = Voice
	v.acceptSnapshot(d)
	v.show(General)
	m := d.Audio.AudioModel
	m.Status = "loading"
	v.AudioChanged(&m)
	v.show(Voice)
	if v.data.Audio.Status != "loading" {
		t.Fatal("missed an audio event while the page was hidden")
	}
	v.show(Skills)
	d.ETag = "next"
	v.acceptSnapshot(d)
	if _, ok := v.recent[pages[Voice].section]; ok {
		t.Fatal("serving two different gateway versions")
	}
	v.Close()
	if len(v.recent) > 0 || v.loaded {
		t.Fatal("cache outlived settings")
	}
}
