package agent

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/channels/pico"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
	"github.com/sipeed/picoclaw/pkg/memory"
	"github.com/sipeed/picoclaw/pkg/providers"
	"github.com/sipeed/picoclaw/pkg/session"
	"github.com/sipeed/picoclaw/pkg/transcript"
)

func TestPicoUploadsStayStructuredAcrossTurns(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	cfg.Agents.Defaults.ModelName = "mock-model"
	cfg.Agents.Defaults.ContextManager = "legacy"
	skill := filepath.Join(cfg.WorkspacePath(), "skills", "review")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("Review this upload"), 0o600); err != nil {
		t.Fatal(err)
	}
	provider := &recordingProvider{}
	al := NewAgentLoop(cfg, bus.NewMessageBus(), provider)
	t.Cleanup(al.Close)
	const id = "74743deb-1eb0-49c6-9daf-376bc2e599c3"
	file := providers.Attachment{
		Type:     "file",
		Filename: "report.txt",
		Ref:      filepath.Join(cfg.WorkspacePath(), ".artifacts", "uploads", id, "report.txt"),
	}
	send := func(requestID, body string, files []providers.Attachment) {
		t.Helper()
		msg := pico.SessionMessage("history", requestID)
		msg.Content, msg.Attachments = body, files
		_, err := al.processMessage(t.Context(), msg)
		if err != nil {
			t.Fatal(err)
		}
	}
	send("msg-file", "", []providers.Attachment{file})
	got := provider.lastMessages[len(provider.lastMessages)-1].Content
	if !strings.Contains(got, "<uploaded_files>") || !strings.Contains(got, file.Filename) {
		t.Fatalf("attachment-only turn was lost: %q", got)
	}
	literal := "Example:\n\n<uploaded_files>\n[{\"filename\":\"sample.txt\",\"content\":\"whole example\"}]\n</uploaded_files>"
	send("msg-text", literal, []providers.Attachment{})
	var user []providers.Message
	for _, msg := range provider.lastMessages {
		if msg.Role == "user" {
			user = append(user, msg)
		}
	}
	if len(user) != 2 || user[0].Content != got || user[1].Content != literal {
		t.Fatalf("incorrect reconstructed model input: %+v", user)
	}
	key, _, err := al.SessionFor(pico.SessionMessage("history", ""))
	if err != nil {
		t.Fatal(err)
	}
	saved, err := al.GetRegistry().GetDefaultAgent().Sessions.GetHistory(t.Context(), key)
	if err != nil {
		t.Fatal(err)
	}
	if len(saved) < 3 || saved[0].Content != "" || len(saved[0].Attachments) != 1 || saved[0].Attachments[0] != file ||
		saved[2].Content != literal || saved[2].Attachments == nil || len(saved[2].Attachments) != 0 {
		t.Fatalf("expected separate content and explicit attachment lists: %+v", saved)
	}
	store := al.GetRegistry().GetDefaultAgent().Sessions.(*session.JSONLBackend).JSONLStore()
	_, page, err := store.GetSessionPage(t.Context(), key, -1, 20)
	if err != nil || len(page.Rows) < 3 || page.Rows[0].ID != "msg-file" || page.Rows[1].ID != "reply:msg-file" ||
		page.Rows[2].ID != "msg-text" {
		t.Fatalf("stored transcript IDs: %+v %v", page.Rows, err)
	}
	send("msg-review", "/use review", []providers.Attachment{file})
	last := provider.lastMessages[len(provider.lastMessages)-1]
	if !strings.Contains(provider.lastMessages[0].Content, "### Skill: review") || last.Role != "user" ||
		last.Content != got {
		t.Fatal("a skill selected with an attachment-only message must run on this turn")
	}
}

func TestPicoHandledMediaPersistsBeforeSteering(t *testing.T) {
	for _, steer := range []bool{false, true} {
		name := "terminal"
		if steer {
			name = "steered"
		}
		t.Run(name, func(t *testing.T) {
			cfg := testConfig(t)
			b := bus.NewMessageBus()
			defer b.Close()
			var provider providers.LLMProvider = &handledMediaProvider{}
			if steer {
				provider = &handledMediaWithSteeringProvider{}
			}
			al := NewAgentLoop(cfg, b, provider)
			defer al.Close()
			files := media.NewFileMediaStore()
			al.SetMediaStore(files)
			channel := &fakeMediaChannel{fakeChannel: fakeChannel{id: "pico"}}
			al.SetChannelManager(newStartedTestChannelManager(t, b, files, "pico", channel))
			path := filepath.Join(t.TempDir(), "photo.png")
			if err := os.WriteFile(path, []byte("test"), 0o600); err != nil {
				t.Fatal(err)
			}
			if steer {
				al.RegisterTool(&handledMediaWithSteeringTool{store: files, path: path, loop: al})
			} else {
				al.RegisterTool(&handledMediaTool{store: files, path: path})
			}
			msg := pico.SessionMessage("media", "msg-photo")
			msg.Content = "send photo"
			msg.Context.Stream = new(false)
			key, _, _ := al.resolveSteeringTarget(msg)
			if _, err := al.processMessage(t.Context(), msg); err != nil {
				t.Fatal(err)
			}
			if len(channel.sentMedia) != 1 {
				t.Fatalf("sent %d", len(channel.sentMedia))
			}
			want := channel.sentMedia[0]
			s := al.GetRegistry().GetDefaultAgent()
			store := s.Sessions.(*session.JSONLBackend).JSONLStore()
			_, page, err := store.GetSessionPage(t.Context(), key, -1, 100)
			if err != nil {
				t.Fatal(err)
			}
			found := 0
			if !steer {
				last := page.Rows[len(page.Rows)-1]
				if last.TurnStatus != transcript.TurnCompleted || last.Usage == nil || last.Content != "" || last.TurnID != msg.Context.UserRecordID {
					t.Fatalf("media-only turn lost metadata or exposed model acknowledgement: %+v", last)
				}
			}
			for _, r := range page.Rows {
				if len(r.Attachments) > 0 {
					found++
					if !r.Presentation || r.ID == "" || r.ID != want.HistoryID || len(r.Attachments) != 1 ||
						r.Attachments[0].Ref != want.Parts[0].Ref {
						t.Fatalf("delivery=%+v", r)
					}
				}
			}
			rows, _, err := memory.ReadTranscript(filepath.Join(s.Workspace, "sessions"), key, 0)
			if found != 1 || err != nil || len(rows) != len(page.Rows) {
				t.Fatalf("deliveries=%d, page=%d, streamed=%d, err=%v", found, len(page.Rows), len(rows), err)
			}
		})
	}
}
