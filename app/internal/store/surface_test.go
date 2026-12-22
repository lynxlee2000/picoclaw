package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/a2ui"
	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func TestThumbnailLRU(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "a2ui.json")
	os.WriteFile(legacy, []byte("x"), 0600)
	c := NewThumbnailCache(root)
	if _, err := os.Stat(legacy); err != nil {
		t.Fatal(err)
	}
	c.limit = 4
	for _, id := range []string{"a", "b"} {
		if err := c.Put(id, 1, false, []byte(id+id)); err != nil {
			t.Fatal(err)
		}
		old := time.Unix(1, 0)
		os.Chtimes(c.path(id, 1, false), old, old)
	}
	c.Read("a", 1, false)
	c.Put("../c", 2, false, []byte("cc"))
	if c.Read("b", 1, false) != nil || string(c.Read("a", 1, false)) != "aa" || string(c.Read("../c", 2, false)) != "cc" || c.Read("../c", 1, false) != nil {
		t.Fatal("LRU")
	}
}

func TestThumbnailThemes(t *testing.T) {
	c := NewThumbnailCache(t.TempDir())
	for dark, value := range map[bool]string{true: "dark", false: "light"} {
		if err := c.Put("test", 2, dark, []byte(value)); err != nil {
			t.Fatal(err)
		}
	}
	if string(c.Read("test", 2, true)) != "dark" || string(c.Read("test", 2, false)) != "light" {
		t.Fatal("theme collision")
	}
}

func TestThumbnailGenerationByKey(t *testing.T) {
	c := NewThumbnailCache(t.TempDir())
	if err := c.Put("a", 1, true, []byte("png")); err != nil {
		t.Fatal(err)
	}
	if string(c.Read("a", 1, true)) != "png" || c.Read("a", 2, true) != nil || c.Read("b", 1, true) != nil || c.Read("a", 1, false) != nil {
		t.Fatal("unrelated thumbnail invalidated")
	}
}

func TestSurfaceLifecycle(t *testing.T) {
	now := time.Now()
	chat := &conversation{}
	commit := func(id, revision, text string) bool {
		raw, _ := json.Marshal(map[string]any{"version": "1.0", "createSurface": map[string]any{"surfaceId": id, "components": []map[string]any{{"id": "root", "component": "Text", "text": text}}}})
		f, e := p.NewActivityFrame(p.EventActivitySnapshot, "", "turn", a2ui.MessageID(id), p.ActivityA2UISurface, p.A2UISurfaceContent{Revision: revision, Operations: []json.RawMessage{raw}})
		if e != nil {
			t.Fatal(e)
		}
		return chat.commitSurface(decodeActivity(streamActivity(f)), "turn", now)
	}
	if !commit("one", "a", "first") || commit("one", "a", "duplicate") || !commit("two", "b", "second") {
		t.Fatal(chat.cardError)
	}
	old := chat.timeline()
	chat.cardRequests = map[string]string{"one": "pending"}
	if !commit("one", "c", "edited") || len(chat.cardRequests) != 0 || len(old) != 2 || old[0].Surface.Components()[0]["text"] != "first" || chat.timeline()[0].Surface.Components()[0]["text"] != "edited" {
		t.Fatal(chat.cardError)
	}
	s := &AppStore{chat: chat}
	s.OpenStage("one")
	if s.StageItem().Revision != "c" {
		t.Fatal("stage")
	}
	del := projectSurface("one", p.A2UISurfaceContent{Operations: []json.RawMessage{json.RawMessage(`{"version":"1.0","deleteSurface":{"surfaceId":"one"}}`)}})
	if !chat.commitSurface(del, "turn", now) || s.StageItem() != nil || len(chat.timeline()) != 1 {
		t.Fatal("delete")
	}
}

func TestReconnectSurfaceManifest(t *testing.T) {
	s := NewAppStore(t.Context(), nil, nil)
	defer s.Close()
	chat := &conversation{ctx: s.ctx, cancel: func() {}, stageID: "keep", cardRequests: map[string]string{"keep": "pending", "gone": "expired"}}
	s.chat = chat
	a, b := &a2ui.Surface{SurfaceID: "keep", Revision: "v1"}, &a2ui.Surface{SurfaceID: "gone", Revision: "v2"}
	chat.surfaces = surfaceIndex{"keep": a, "gone": b}
	chat.addMessage(surfaceRow("keep", "active", time.Now()))
	chat.addMessage(surfaceRow("gone", "removed", time.Now()))
	before := s.Snapshot()
	hello := func(ids *[]string) {
		s.ApplyStreamFrame(p.MustStreamFrame(p.FrameServerHello, "", "", p.ServerHelloPayload{ProtocolVersion: p.StreamProtocolVersion, ActiveSurfaceIDs: ids}))
	}
	hello(nil)
	if len(chat.surfaces) != 2 || len(chat.cardRequests) != 2 || s.StageItem() != a {
		t.Fatal("absent inventory discarded state")
	}
	hello(&[]string{"keep"})
	if chat.commitSurface(surfaceChange{id: "keep", item: &a2ui.Surface{SurfaceID: "keep", Revision: "v1"}}, "turn", time.Now()) {
		t.Fatal("unchanged revision replaced")
	}
	if len(chat.timeline()) != 1 || s.StageItem() != a || len(chat.cardRequests) != 1 || chat.cardRequests["keep"] != "pending" || !chat.timeline()[0].PendingAction || !s.Snapshot().SurfaceRetired("gone") || before.SurfaceRetired("gone") {
		t.Fatal(chat.timeline(), chat.cardRequests)
	}
	hello(&[]string{})
	if s.StageItem() != nil || len(chat.surfaces) != 0 || len(chat.cardRequests) != 0 || len(chat.timeline()) != 0 {
		t.Fatal("authoritative empty manifest left stale state")
	}
}
