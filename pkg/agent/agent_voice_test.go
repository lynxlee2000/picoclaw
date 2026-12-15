package agent

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sipeed/picoclaw/pkg/audio/asr"
	"github.com/sipeed/picoclaw/pkg/bus"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/media"
)

type voiceTestTTSProvider struct{}

func (voiceTestTTSProvider) Name() string { return "test-tts" }

func (voiceTestTTSProvider) Synthesize(_ context.Context, text string) (io.ReadCloser, error) {
	return io.NopCloser(strings.NewReader(text)), nil
}

func TestVoiceModeSendsAudioForFinalChatResponse(t *testing.T) {
	for _, tc := range []struct {
		name      string
		mode      string
		withAudio bool
		wantAudio bool
	}{
		{name: "tts text", mode: "tts", wantAudio: true},
		{name: "on text", mode: "on"},
		{name: "on audio", mode: "on", withAudio: true, wantAudio: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := &config.Config{Agents: config.AgentsConfig{Defaults: config.AgentDefaults{
				Workspace: t.TempDir(), ModelName: "test-model", MaxTokens: 4096, MaxToolIterations: 10,
			}}}
			msgBus := bus.NewMessageBus()
			al := NewAgentLoop(cfg, msgBus, &simpleMockProvider{response: "spoken reply"})
			store := media.NewFileMediaStore()
			al.SetMediaStore(store)
			al.mu.Lock()
			al.ttsProvider = voiceTestTTSProvider{}
			al.mu.Unlock()

			msg := testInboundMessage(bus.InboundMessage{
				Channel: "telegram", ChatID: "chat-1", SenderID: "user-1", Content: "hello",
			})
			if tc.withAudio {
				path := filepath.Join(t.TempDir(), "voice.ogg")
				if err := os.WriteFile(path, []byte("audio"), 0o600); err != nil {
					t.Fatal(err)
				}
				ref, err := store.Store(path, media.MediaMeta{
					Filename: "voice.ogg", ContentType: "audio/ogg",
				}, "incoming")
				if err != nil {
					t.Fatal(err)
				}
				msg.Media = []string{ref}
			}
			route, _, err := al.resolveMessageRoute(msg)
			if err != nil {
				t.Fatal(err)
			}
			sessionKey := resolveScopeKey(al.allocateRouteSession(route, msg).SessionKey, msg.SessionKey)
			if err := al.setVoiceMode(sessionKey, tc.mode); err != nil {
				t.Fatal(err)
			}

			al.acceptRequest(t.Context(), msg)
			if w := al.sessionOwner(sessionKey); w != nil {
				<-w.done
			}

			select {
			case got := <-msgBus.OutboundChan():
				if got.Content != "spoken reply" {
					t.Fatalf("outbound content = %q", got.Content)
				}
			default:
				t.Fatal("missing final text response")
			}
			select {
			case got := <-msgBus.OutboundMediaChan():
				if !tc.wantAudio {
					t.Fatalf("unexpected voice response: %+v", got)
				}
				if len(got.Parts) != 1 {
					t.Fatalf("voice response parts = %d", len(got.Parts))
				}
				path, _, err := store.ResolveWithMeta(got.Parts[0].Ref)
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = os.Remove(path) })
			default:
				if tc.wantAudio {
					t.Fatal("missing voice response")
				}
			}
		})
	}
}

func TestVoiceModeConcurrentWithProviderReload(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	al := NewAgentLoop(cfg, bus.NewMessageBus(), &mockProvider{})

	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 1000 {
			_ = al.setVoiceMode("session", "tts")
		}
	}()
	for range 5 {
		if err := al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, cfg); err != nil {
			t.Fatal(err)
		}
	}
	<-done
}

type spyCloudTranscriber struct {
	calls atomic.Int32
}

func (*spyCloudTranscriber) Name() string { return "spy-cloud" }

func (s *spyCloudTranscriber) Transcribe(context.Context, string) (*asr.TranscriptionResponse, error) {
	s.calls.Add(1)
	return &asr.TranscriptionResponse{Text: "cloud text"}, nil
}

func TestReloadProviderAndConfig_AtomicallyDisablesCloudTranscriberOnLocalMode(t *testing.T) {
	cfg := config.DefaultConfig()
	cfg.Agents.Defaults.Workspace = t.TempDir()
	al := NewAgentLoop(cfg, bus.NewMessageBus(), &mockProvider{})
	t.Cleanup(al.Close)

	store := media.NewFileMediaStore()
	al.SetMediaStore(store)
	spy := &spyCloudTranscriber{}
	al.SetTranscriber(spy)

	audioPath := filepath.Join(t.TempDir(), "note.ogg")
	if err := os.WriteFile(audioPath, []byte("ogg-bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	ref, err := store.Store(audioPath, media.MediaMeta{
		Filename:    "note.ogg",
		ContentType: "audio/ogg",
	}, "incoming")
	if err != nil {
		t.Fatal(err)
	}

	localCfg := config.DefaultConfig()
	localCfg.Agents.Defaults.Workspace = cfg.Agents.Defaults.Workspace
	localCfg.Voice.Provider = "local"
	if err := al.ReloadProviderAndConfig(context.Background(), &mockProvider{}, localCfg); err != nil {
		t.Fatalf("ReloadProviderAndConfig() error = %v", err)
	}

	if got := al.Transcriber(); got != nil {
		t.Fatalf("Transcriber() after switching to local = %v, want nil", got)
	}
	msg := bus.InboundMessage{
		Channel: "telegram",
		ChatID:  "chat-1",
		Content: "[voice]",
		Media:   []string{ref},
	}
	_, transcribed := al.transcribeAudioInMessage(context.Background(), msg)
	if transcribed {
		t.Fatal("transcribeAudioInMessage transcribed audio after switching to local provider")
	}
	if spy.calls.Load() != 0 {
		t.Fatalf("cloud transcriber was called %d times after switching to local", spy.calls.Load())
	}
}
