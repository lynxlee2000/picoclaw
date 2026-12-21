package memory

import (
	"os"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/genui"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestHistoryEditPreservesIdentityVisibilityAndToolState(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "compaction"
	now := time.Now().UTC()
	same := providers.Message{Role: "user", Content: "identical", CreatedAt: &now}
	for _, entry := range []transcript.Entry{
		{ID: "head", Message: same},
		{ID: "drop", Message: same},
		{ID: "private", Message: same, ModelOnly: true},
		{ID: "public", Message: same},
		{ID: "tool", Message: providers.Message{Role: "tool", ToolCallID: "one", Content: "long output"}, ToolState: "failed"},
	} {
		if err := s.AppendEntry(ctx, key, entry); err != nil {
			t.Fatal(err)
		}
	}
	presentTestCard(t, s, key, "card", "caption", true)
	history, err := s.GetHistory(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	edit := transcript.HistoryEdit{
		SourceCount: len(history),
		Start:       1,
		End:         2,
		Messages:    append(history[:1:1], history[2:]...),
	}
	edit.Messages[3].Content = "archived"
	if editErr := s.EditHistory(ctx, key, edit); editErr != nil {
		t.Fatal(editErr)
	}
	meta, page, err := s.GetSessionPage(ctx, key, -1, 20)
	if err != nil {
		t.Fatal(err)
	}
	if meta.MessageCount != 4 || meta.Count != 6 || meta.Preview != "identical" || len(page.Rows) != 5 ||
		page.Rows[0].ID != "head" || page.Rows[1].ID != "drop" || !page.Rows[1].Presentation ||
		page.Rows[2].ID != "public" || page.Rows[3].ID != "tool" ||
		page.Rows[3].Content != "archived" || page.Rows[3].ToolState != "failed" || page.Rows[4].Content != "caption" {
		t.Fatalf("rewritten metadata=%+v rows=%+v", meta, page.Rows)
	}
	if err := s.AddMessage(ctx, key, "user", "arrived during compaction"); err != nil {
		t.Fatal(err)
	}
	if err := s.EditHistory(ctx, key, transcript.HistoryEdit{SourceCount: 4, Messages: edit.Messages}); err == nil {
		t.Fatal("stale compaction overwrote an appended message")
	}
	if current, err := s.GetHistory(
		ctx,
		key,
	); err != nil || len(current) != 5 ||
		current[4].Content != "arrived during compaction" {
		t.Fatalf("lost subsequent append: %+v %v", current, err)
	}
}

func TestCompactionPreservesDisplayAndLivePresentations(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "chat"
	add := func(role, text string) {
		t.Helper()
		if err := s.AddMessage(ctx, key, role, text); err != nil {
			t.Fatal(err)
		}
	}
	canvas := func(text string, op genui.Op) genui.Item {
		t.Helper()
		view, err := s.Present(ctx, key, nil, &transcript.Output{
			CreatedAt: time.Now(), Text: text, Operations: []genui.Op{op},
		})
		if err != nil || len(view.Items) != 2 {
			t.Fatalf("canvas: %+v %v", view, err)
		}
		return view.Items[1]
	}
	add("user", "first")
	card := presentTestCard(t, s, key, "form", "choose", true).Items[0]
	doc := canvas("draft", genui.Op{Kind: genui.OpUpsertCanvas, ID: "doc",
		Canvas: &genui.CanvasDoc{Kind: genui.CanvasHTML, Source: "v1"}})
	add("assistant", "ready")
	add("user", "second")
	add("assistant", "done")
	add("user", "latest")
	check := func(key string, count int, cardText, canvasText string) {
		t.Helper()
		history, err := s.GetHistory(ctx, key)
		if err != nil || len(history) != count || history[count-1].Content != "latest" {
			t.Fatalf("model: %+v %v", history, err)
		}
		view, err := s.Present(ctx, key, nil, nil)
		if err != nil || len(view.Items) != 2 || view.Items[0].Fallback != cardText || view.Items[1].Fallback != canvasText {
			t.Fatalf("view: %+v %v", view, err)
		}
		want := []string{"first", cardText, canvasText, "ready", "second", "done", "latest"}
		meta, page, err := s.GetSessionPage(ctx, key, -1, 20)
		if err != nil || meta.MessageCount != len(history) || meta.Preview != "first" || meta.DisplayCount == nil ||
			*meta.DisplayCount != page.DisplayTotal || page.DisplayTotal != len(want) || len(page.Rows) != len(want) {
			t.Fatalf("meta=%+v page=%+v err=%v", meta, page, err)
		}
		rows, _, err := ReadTranscript(s.dir, key, meta.Skip)
		if err != nil || !reflect.DeepEqual(rows, page.Rows) ||
			rows[1].CardID != view.Items[0].InstanceID || rows[2].CardID != view.Items[1].InstanceID {
			t.Fatalf("transcript=%+v page=%+v err=%v", rows, page, err)
		}
		for i, text := range want {
			if rows[i].Content != text || rows[i].Presentation != (i < len(want)-count) {
				t.Fatalf("row %d: %+v, want %q", i, rows[i], text)
			}
		}
	}
	compact := func() {
		t.Helper()
		history, err := s.GetHistory(ctx, key)
		if err != nil || len(history) < 2 {
			t.Fatalf("load: %+v %v", history, err)
		}
		if err := s.EditHistory(ctx, key, transcript.HistoryEdit{
			SourceCount: len(history), End: 2, Messages: history[2:],
		}); err != nil {
			t.Fatal(err)
		}
	}
	compact()
	check(key, 3, "choose", "draft")
	updated := presentTestCard(t, s, key, "form", "chosen", false)
	patched := canvas("final", genui.Op{Kind: genui.OpPatchCanvas, ID: "doc",
		Edits: []genui.Edit{{OldText: "v1", NewText: "v2"}}})
	if updated.Items[0].InstanceID != card.InstanceID || patched.InstanceID != doc.InstanceID || patched.Canvas.Source != "v2" {
		t.Fatal("updates did not patch the original instances")
	}
	compact()
	if err := s.Compact(ctx, key); err != nil {
		t.Fatal(err)
	}
	check(key, 1, "chosen", "final")
	_, older, err := s.GetSessionPage(ctx, key, 3, 3)
	if err != nil || len(older.Rows) != 3 || older.Rows[1].Content != "chosen" || older.Rows[2].Content != "final" {
		t.Fatalf("older page: %+v %v", older, err)
	}
	if err := s.ForkSession(ctx, key, -1, "branch", "", nil); err != nil {
		t.Fatal(err)
	}
	check("branch", 1, "chosen", "final")
	if err := s.SetHistory(ctx, "branch", nil); err != nil {
		t.Fatal(err)
	}
	meta, page, err := s.GetSessionPage(ctx, "branch", -1, 20)
	if err != nil || meta.Preview != "" || len(page.Rows) != 0 || page.Sequence != 0 {
		t.Fatalf("explicit clear kept archived rows: %+v %v", page, err)
	}
}

func TestCompactionArchivesOnlyPublicBodies(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "public"
	calls := []providers.ToolCall{{
		ID: "tool", Function: &providers.FunctionCall{Name: "read_file", Arguments: "secret arguments"},
		ExtraContent: &providers.ExtraContent{ToolFeedbackExplanation: "reading"},
	}}
	entries := []transcript.Entry{
		{ModelOnly: true, Message: providers.Message{Role: "user", Content: "secret input"}},
		{ID: "ask", Message: providers.Message{Role: "user", Content: "question"}},
		{Message: providers.Message{Role: "assistant", ToolCalls: calls}},
		{Message: providers.Message{Role: "tool", ToolCallID: "tool", Content: "secret result"}},
		{Message: providers.Message{Role: "assistant", Content: " reading ", ToolCalls: calls}},
		{Message: providers.Message{Role: "assistant", Content: "   "}},
		{Message: providers.Message{Role: "assistant", Attachments: []providers.Attachment{{Ref: "/secret"}}}},
		{ID: "reply", Split: true, Message: providers.Message{Role: "assistant", ToolCalls: calls,
			Content: "one" + transcript.MessageSplitMarker + "two", ReasoningContent: "secret thought"}},
		{ID: "file", ModelOnly: true, TurnStatus: transcript.TurnCompleted, Message: providers.Message{
			Role: "assistant", Content: "secret ack", ModelName: "model", Attachments: []providers.Attachment{{Ref: "media://file"}},
		}},
		transcript.StoppedReply("stop", "partial", true),
		{ID: "fail", TurnStatus: transcript.TurnFailed, Message: providers.Message{Role: "assistant"}},
	}
	for _, entry := range entries {
		if err := s.AppendEntry(ctx, key, entry); err != nil {
			t.Fatal(err)
		}
	}
	count := len(entries) - 1 // failed delivery is already display-only
	if err := s.EditHistory(ctx, key, transcript.HistoryEdit{SourceCount: count, End: count}); err != nil {
		t.Fatal(err)
	}
	meta, page, err := s.GetSessionPage(ctx, key, -1, 20)
	if err != nil || meta.MessageCount != 0 || meta.Preview != "question" || meta.DisplayCount == nil ||
		*meta.DisplayCount != page.DisplayTotal || page.DisplayTotal != 6 || len(page.Rows) != 6 {
		t.Fatalf("meta=%+v page=%+v err=%v", meta, page, err)
	}
	rows, _, err := ReadTranscript(s.dir, key, meta.Skip)
	if err != nil || !reflect.DeepEqual(rows, page.Rows) || rows[0].ID != "ask" ||
		rows[1].Content != " reading " || rows[2].ID != "reply" || !rows[2].Split ||
		rows[3].Content != "" || rows[3].ModelName != "model" || rows[3].TurnStatus != transcript.TurnCompleted ||
		len(rows[3].Attachments) != 1 || rows[4].Content != "partial" || rows[4].TurnStatus != transcript.TurnStopped ||
		rows[5].TurnStatus != transcript.TurnFailed {
		t.Fatalf("archived rows: %+v %v", rows, err)
	}
	data, err := os.ReadFile(s.jsonlPath(key))
	if err != nil || strings.Contains(string(data), "secret") || strings.Contains(string(data), "tool_calls") ||
		strings.Contains(string(data), "[The user stopped") {
		t.Fatalf("private data in archive: %s %v", data, err)
	}
}

func TestPresentationFieldOrderAndMetadataOnlyList(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "permuted"
	if err := s.AddMessage(ctx, key, "user", "first"); err != nil {
		t.Fatal(err)
	}
	data := []byte(
		"  { \"role\":\"assistant\", \"content\":\"delivered\", \"record_id\":\"one\", \"pres\\u0065ntation\" : {} }\n",
	)
	f, err := os.OpenFile(s.jsonlPath(key), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		t.Fatalf("append: %v, close: %v", err, closeErr)
	}
	model, err := s.GetHistory(ctx, key)
	if err != nil || len(model) != 1 || model[0].Content != "first" {
		t.Fatalf("model: %+v, %v", model, err)
	}
	_, page, err := s.GetSessionPage(ctx, key, -1, 10)
	if err != nil || len(page.Rows) != 2 || page.Rows[1].ID != "one" || page.Rows[1].Content != "delivered" {
		t.Fatalf("transcript: %+v, %v", page, err)
	}
	meta, err := s.GetSessionMeta(ctx, key)
	if err != nil || meta.MessageCount != 1 || meta.Count != 2 {
		t.Fatalf("meta: %+v %v", meta, err)
	}
	// A list query must not depend on reading the full journal.
	if renameErr := os.Rename(s.jsonlPath(key), s.jsonlPath(key)+".offline"); renameErr != nil {
		t.Fatal(renameErr)
	}
	list, err := s.ListSessionMetas(ctx)
	if err != nil || len(list) != 1 || list[0].Preview != "first" || list[0].Count != 2 || list[0].MessageCount != 1 {
		t.Fatalf("list: %+v %v", list, err)
	}
}

func TestPreviewNeverCopiesPrivateInputOrUploadPaths(t *testing.T) {
	s := newTestStore(t)
	ctx := t.Context()
	const key = "uploads"
	if err := s.AddModelMessage(ctx, key, providers.Message{Role: "user", Content: "private action"}); err != nil {
		t.Fatal(err)
	}
	const footer = "\n\n<uploaded_files>\n[{\"filename\":\"secret.txt\",\"path\":\"/workspace/.artifacts/uploads/74743deb-1eb0-49c6-9daf-376bc2e599c3/secret.txt\"}]\n</uploaded_files>"
	if err := s.AddMessage(ctx, key, "user", footer); err != nil {
		t.Fatal(err)
	}
	metas, err := s.ListSessionMetas(ctx)
	if err != nil || len(metas) != 1 || metas[0].Preview != "[attachment]" {
		t.Fatalf("preview: %+v %v", metas, err)
	}
	if err = s.SetHistory(
		ctx,
		key,
		[]providers.Message{{Role: "user", Content: footer, Attachments: []providers.Attachment{}}},
	); err != nil {
		t.Fatal(err)
	}
	metas, err = s.ListSessionMetas(ctx)
	if err != nil || len(metas) != 1 || !strings.HasPrefix(metas[0].Preview, "<uploaded_files>") {
		t.Fatalf("lost literal upload example: %+v %v", metas, err)
	}
}
