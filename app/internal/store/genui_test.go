package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	p "github.com/sipeed/picoclaw/pkg/controlapi/protocol"
	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestGenUIFrames(t *testing.T) {
	now := time.Now()
	chat := &conversation{}
	frame := func(k string, v any) p.StreamFrame {
		typ := p.EventActivityDelta
		if k == p.ActivityGenUISnapshot {
			typ = p.EventActivitySnapshot
		}
		f, e := p.NewActivityFrame(typ, "", "turn", "msg", k, v)
		if e != nil {
			t.Fatal(e)
		}
		return f
	}
	pv := p.GenUIPreviewContent{PreviewID: "one", Revision: 2, State: "streaming", Kind: "canvas", Title: "Demo", CanvasKind: "html", CanvasChunk: "start"}
	chat.applyCardPreview(frame(p.ActivityGenUIPreview, pv), now)
	pv.Revision = 1
	pv.CanvasChunk = "old"
	chat.applyCardPreview(frame(p.ActivityGenUIPreview, pv), now)
	if rows := chat.timeline(); len(rows) != 1 || !rows[0].GenUIStreaming || rows[0].GenUIItem.Canvas.Source != "start" {
		t.Fatal(rows)
	}
	delta := func(seq uint64, text string) cardChange {
		ops, _ := json.Marshal([]genui.Op{{ID: "demo", InstanceID: "abc", Kind: genui.OpUpsertCanvas, Canvas: &genui.CanvasDoc{Source: text, Kind: "html", Interactive: true}}})
		return projectCardFrame(chat.cards, frame(p.ActivityGenUIDelta, p.GenUIDeltaContent{Epoch: "e", Sequence: seq, Operations: ops, PreviewID: "one"}), now)
	}
	if !chat.commitCard(delta(1, "first")) || chat.stageID != "" || len(chat.timeline()) != 1 || chat.timeline()[0].GenUIStreaming {
		t.Fatal(chat.cardError, chat.stageID)
	}
	if chat.commitCard(delta(1, "repeat")) || !delta(3, "gap").resync {
		t.Fatal("ordering")
	}
	chat.cardRequests = map[string]cardRequest{"abc": {id: "req"}}
	chat.commitCard(delta(2, "second"))
	if len(chat.cardRequests) != 0 || chat.timeline()[0].GenUIItem.History[0].Canvas.Source != "first" {
		t.Fatal("revision")
	}
	data, _ := json.Marshal(chat.cards.Items)
	restored := &conversation{}
	if !restored.commitCard(projectCardFrame(genui.Snapshot{}, frame(p.ActivityGenUISnapshot, p.GenUISnapshotContent{Epoch: "e", Sequence: 2, Items: data}), now)) || restored.activeCards["abc"].Canvas.Source != "second" {
		t.Fatal("restore")
	}
	s := &AppStore{chat: restored}
	s.OpenStage("abc", 1)
	if item, r := s.StageItem(); r != 1 || item.InstanceID != "abc" {
		t.Fatal("selection")
	}
	pv = p.GenUIPreviewContent{PreviewID: "two", Revision: 1, State: "streaming", Kind: "card", Card: json.RawMessage(`{"root":{"type":"Text","props":{"text":"ok"}}}`)}
	chat.applyCardPreview(frame(p.ActivityGenUIPreview, pv), now)
	if len(chat.cardPreviews) != 1 {
		t.Fatal("card preview")
	}
	pv.State = "clear"
	chat.applyCardPreview(frame(p.ActivityGenUIPreview, pv), now)
	if len(chat.cardPreviews) != 0 {
		t.Fatal("clear")
	}
}
func TestThumbnailLRU(t *testing.T) {
	root := t.TempDir()
	legacy := filepath.Join(root, "a2ui.json")
	os.WriteFile(legacy, []byte("x"), 0600)
	c := NewThumbnailCache(root)
	if _, err := os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal(err)
	}
	c.limit = 4
	for _, id := range []string{"a", "b"} {
		if err := c.Put(id, 1, []byte(id+id)); err != nil {
			t.Fatal(err)
		}
		old := time.Unix(1, 0)
		os.Chtimes(c.path(id, 1), old, old)
	}
	c.Read("a", 1)
	c.Put("../c", 2, []byte("cc"))
	if c.Read("b", 1) != nil || string(c.Read("a", 1)) != "aa" || string(c.Read("../c", 2)) != "cc" || c.Read("../c", 1) != nil {
		t.Fatal("LRU")
	}
}
