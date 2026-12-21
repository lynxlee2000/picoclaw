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
		f, e := p.NewActivityFrame(p.EventActivitySnapshot, "", "turn", "msg", k, v)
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

func TestStageCreationConsumedOnce(t *testing.T) {
	chat := &conversation{}
	s := &AppStore{chat: chat}
	commit := func(id string, seq uint64, wide bool) {
		ops, _ := json.Marshal(
			[]genui.Op{
				{
					ID:         id,
					InstanceID: id,
					Kind:       genui.OpUpsertCanvas,
					Canvas: &genui.CanvasDoc{
						Source:    "<b>" + id + "</b>",
						Kind:      "html",
						Placement: genui.PlacementStage,
					},
				},
			},
		)
		f, err := p.NewActivityFrame(
			p.EventActivitySnapshot,
			"",
			"turn",
			"msg",
			p.ActivityGenUIDelta,
			p.GenUIDeltaContent{Epoch: "e", Sequence: seq, Operations: ops},
		)
		if err != nil || !chat.commitCard(projectCardFrame(chat.cards, f, time.Now())) || chat.cardError != nil {
			t.Fatal(err, chat.cardError)
		}
		s.ConsumeStageRequest(wide)
	}
	commit("first", 1, true)
	if chat.stageID != "first" {
		t.Fatal(chat.stageID)
	}
	s.OpenStage("", 0)
	commit("first", 2, true)
	if chat.stageID != "" {
		t.Fatal("reopened on revision")
	}
	commit("second", 3, false)
	s.ConsumeStageRequest(true)
	if chat.stageID != "" {
		t.Fatal("narrow creation reopened")
	}
	commit("third", 4, true)
	if chat.stageID != "third" {
		t.Fatal(chat.stageID)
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
	if c.Generation("a", 1, true) == 0 || c.Generation("a", 2, true) != 0 || c.Generation("b", 1, true) != 0 || c.Generation("a", 1, false) != 0 {
		t.Fatal("unrelated thumbnail invalidated")
	}
}
