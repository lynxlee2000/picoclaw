package memory

import (
	"os"
	"strings"
	"testing"
	"time"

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
	if meta.MessageCount != 4 || meta.Count != 5 || meta.Preview != "identical" || len(page.Rows) != 4 ||
		page.Rows[0].ID != "head" || page.Rows[1].ID != "public" || page.Rows[2].ID != "tool" ||
		page.Rows[2].Content != "archived" || page.Rows[2].ToolState != "failed" || page.Rows[3].Content != "caption" {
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
