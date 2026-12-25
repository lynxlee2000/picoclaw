package chat

import (
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/testgateway"
	"github.com/sipeed/picoclaw/app/internal/ui/shell"
	"github.com/sipeed/picoclaw/pkg/agent"
	"github.com/sipeed/picoclaw/pkg/config"
	"github.com/sipeed/picoclaw/pkg/providers"
)

func saveE2ESnapshot(t *testing.T, tt *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("PICOBOT_SNAPSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tt.Image()); err != nil {
		t.Fatal(err)
	}
}

func newFullStackChat(t *testing.T, provider providers.LLMProvider) (*harness, testgateway.Local, *agent.AgentLoop) {
	t.Helper()
	return fullStackChatWithConfig(t, provider, nil)
}

func fullStackChatWithConfig(t *testing.T, provider providers.LLMProvider, configure func(*config.Config)) (*harness, testgateway.Local, *agent.AgentLoop) {
	t.Helper()
	return fullStackChatWithHTTP(t, provider, configure, nil)
}

func fullStackChatWithHTTP(t *testing.T, provider providers.LLMProvider, configure func(*config.Config), wrap func(http.Handler) http.Handler) (*harness, testgateway.Local, *agent.AgentLoop) {
	t.Helper()
	localHost, al := testgateway.Start(t, provider, configure, wrap)
	return connectChatClient(t, localHost), localHost, al
}

func connectChatClient(t *testing.T, localHost testgateway.Local) *harness {
	t.Helper()
	updates := make(chan func(), 256)
	appStore := store.NewAppStore(t.Context(), nil, localHost)
	t.Cleanup(appStore.Close)
	appStore.Dispatch = func(fn func()) {
		select {
		case updates <- fn:
		case <-t.Context().Done():
		}
	}
	pane := New(appStore, shell.Mobile)
	appStore.Notify = pane.Update
	t.Cleanup(pane.Close)
	shellState := shell.New()
	shellState.RightOpen = false

	tt := ui.NewTester(func(c *ui.Context) {
		shell.View(c, shellState, shell.WithChat(shellState, pane))
	}, 1040, 720)
	tt.SetLocale("zh-Hans")

	pane.Start()
	f := &harness{Tester: tt, pane: pane, updates: updates}
	f.wait(t, func() bool {
		return appStore.Snapshot().ChatConnected && tt.HasText("有什么可以帮你？")
	})
	return f
}
