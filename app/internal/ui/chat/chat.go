// Package chat connects the native message composer to a PicoBot session.
package chat

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/egoist/mygo/plugins/glass"
	"github.com/egoist/mygo/plugins/loading"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/sipeed/picoclaw/app/internal/client"
	"github.com/sipeed/picoclaw/app/internal/iosnav"
	"github.com/sipeed/picoclaw/app/internal/preferences"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/attachment"
	"github.com/sipeed/picoclaw/app/internal/ui/composer"
	"github.com/sipeed/picoclaw/app/internal/ui/icons"
	"github.com/sipeed/picoclaw/app/internal/ui/message"
	native "github.com/sipeed/picoclaw/app/internal/ui/surface"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/app/locales"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"

	"github.com/sipeed/picoclaw/pkg/textutil"
)

type conversation struct{ gateway, chat string }

type draft struct {
	*composer.Composer
	title      string
	quote      string
	sessionKey string

	attachments       []draftAttachment
	attachmentLoads   []attachmentLoad
	attachmentScroll  ui.ScrollState
	attachmentSerial  uint64
	sending, stopping bool
	problem           string
	problemVersion    uint64
}

// conversationUI owns transient row and list state. Replacing it on a
// switch retires all identities together while keeping drafts separate.
type conversationUI struct {
	sent               map[string]sentMessage
	thoughts           map[any]*thoughtState
	tools              map[any]*toolView
	expandedTurns      map[turnKey]bool
	rows               []timelineRow
	sources            map[any]*sourceView
	surfaces           map[string]*native.State
	list               ui.ListState
	scroll             ui.ScrollState
	bottomScroll       bottomScroll
	failovers          map[any]bool
	openStatsKey       any
	mobileMenu         mobileMessageMenu
	contextPopoverOpen bool
	dismissedChatErr   string
}

var (
	scrollToBottomGlide = ui.Animation{
		Duration: 320 * time.Millisecond,
		Ease:     ui.CubicBezier(0.25, 0.1, 0.25, 1),
	}
	scrollToBottomFade  = ui.Animation{Duration: 160 * time.Millisecond, Ease: ui.EaseOut}
	scrollToBottomPress = ui.Animation{Duration: 90 * time.Millisecond, Ease: ui.EaseOut}
)

type bottomScroll struct {
	active       bool
	start        time.Time
	progress     float64
	committedY   float32
	hasCommitted bool
}

func (b *bottomScroll) begin(now time.Time) {
	*b = bottomScroll{active: true, start: now}
}

func (b *bottomScroll) stop() {
	*b = bottomScroll{}
}

func newConversationUI() conversationUI {
	return conversationUI{
		list:     ui.ListState{FollowEnd: true},
		sent:     make(map[string]sentMessage),
		surfaces: make(map[string]*native.State),
	}
}

type sentMessage struct {
	retained bool
	quote    string
	text     composer.Draft
	previews []attachment.Preview
}

func (d *draft) setProblem(problem string) {
	d.problem, d.problemVersion = problem, d.Version()
}

// Pane is window-local. Only the layout state in shell.State is persisted
// by MyGo, never a pairing code, live client, or editor.
type Pane struct {
	OpenModelSettings                   func()
	Prefs                               *preferences.Preferences
	ModifierSend, HideStream, HideTools bool
	ComposerGlass                       ui.PlatformView
	DrawerDepth                         float32
	composerBounds                      ui.Handle
	FloatingComposer                    bool
	KeyboardEdge                        float32 // Presented distance from the bottom of the UIKit host.
	// PickFiles opens the platform dialog from a worker goroutine.
	PickFiles func(title string) ([]string, error)

	// SaveFile opens the platform save dialog from a worker goroutine.
	SaveFile func(title, filename string) (string, error)

	// ComposerSlots supplies conversation-specific content when there is no
	// command waiting for a decision. It runs on the UI thread.
	ComposerSlots func(*ui.Context) composer.Slots

	// MessageSlots can replace or augment individual parts of a message.
	MessageSlots func(store.ChatMessage, message.Slots) message.Slots

	// WebHost renders interactive HTML/SVG/Mermaid canvases directly inline inside chat messages.
	WebHost interface {
		native.WebHost
		Reset()
		Prune(string)
	}

	// StartQRScanner opens the native camera QR scanner on iOS/Android.
	StartQRScanner func(func(string)) (QRScanner, error)

	record                             recordFunc
	recording                          *recording
	speech                             *speechPanel
	audioEvent                         *protocol.AudioModel
	media                              mediaController
	ui                                 conversationUI
	store                              *store.AppStore
	snapshot                           store.Snapshot
	ctx                                context.Context
	cancel, cancelLoad                 context.CancelFunc
	gateway                            store.GatewayRef
	settingsEpoch                      uint64
	catalog                            catalog
	modelState                         chatModelState
	current                            conversation
	input                              *draft
	drafts                             map[conversation]*draft
	phone                              bool
	slots, approvalSlotsState          composer.SlotState
	reviewToken                        string
	approvals                          map[string]*approvalPrompt
	viewer                             attachment.Viewer
	md, mdPhone                        markdown.Options
	connecting, connectFailed, pairing bool
	address, code                      string
	scanner                            QRScanner
	scannerGen                         uint64
	overlayGen                         uint64
	pairError                          string
	frameNow                           time.Time
	sidebarReady                       bool
	sidebarGateway, sidebarSelected    string
	sidebarSessions                    []protocol.SessionSummary
	toasts                             []string
	voiceHint                          string
	voiceHintUntil                     time.Time
}

func (p *Pane) setVoiceHint(message string) {
	p.voiceHint = message
	p.voiceHintUntil = time.Time{}
}

func (p *Pane) clearVoiceHint() {
	p.voiceHint = ""
	p.voiceHintUntil = time.Time{}
}

func (p *Pane) notify(message string) {
	if message != "" {
		p.toasts = append(p.toasts, message)
	}
}

func (p *Pane) flushToasts(c *ui.Context) {
	for _, msg := range p.toasts {
		c.Toast(msg)
	}
	p.toasts = p.toasts[:0]
}

func (p *Pane) dispatch(fn func()) {
	if p != nil && p.store != nil {
		if d := p.store.Dispatcher(); d != nil {
			d(fn)
		}
	}
}

// DismissOverlays closes any transient popovers, sheets, preview viewers,
// pairing modals, or native message overlays owned by the chat pane.
func (p *Pane) DismissOverlays() {
	if p == nil {
		return
	}
	p.modelState.picker.Open = false
	p.dismissMobileOverlay()
	p.ui.mobileMenu.statsOpen = false
	p.ui.openStatsKey = nil
	p.ui.contextPopoverOpen = false
	p.reviewToken = ""
	p.viewer.Close()
	p.stopScanner()
	p.pairing = false
}

// PauseMedia pauses any active inline audio or video playback in the pane.
func (p *Pane) PauseMedia() {
	if p == nil {
		return
	}
	p.media.pauseAll()
}

func (p *Pane) clockNow() time.Time {
	if !p.frameNow.IsZero() {
		return p.frameNow
	}
	return time.Now()
}

func New(s *store.AppStore, phone bool) *Pane {
	ctx, cancel := context.WithCancel(context.Background())
	cat := newCatalog()
	p := &Pane{record: defaultRecorder(), phone: phone, store: s, ctx: ctx, cancel: cancel, catalog: cat, input: &draft{Composer: cat.editor("")},
		drafts: make(map[conversation]*draft), ui: newConversationUI(), md: chatMarkdownOptions(), mdPhone: chatMarkdownOptions()}
	p.mdPhone.ShareSelection = true
	return p
}

func (p *Pane) closeSentPreviews() {
	for _, cached := range p.ui.sent {
		closePreviews(cached.previews)
	}
}

func (p *Pane) Close() {
	p.stopScanner()
	p.dismissMobileOverlay()
	p.CancelVoice()
	p.viewer.Close()
	p.closeSentPreviews()
	if p.input != nil {
		closeDraftAttachments(p.input.attachments)
		p.input.attachments = nil
	}
	for _, d := range p.drafts {
		closeDraftAttachments(d.attachments)
		d.attachments = nil
	}
	p.media.clear()
	p.cancel()
}

// Update runs on the store's UI dispatcher, never as part of a layout pass.
func (p *Pane) Update(change store.Change) {
	if p.ctx.Err() != nil {
		return
	}
	snapshot := p.store.Snapshot()
	// Approval releases the original call. Keep the decision in the store,
	// but omit its receipt when projecting the timeline.
	snapshot.Messages = slices.DeleteFunc(snapshot.Messages, func(m *store.ChatMessage) bool {
		return m.ApprovalCard != nil && m.ApprovalCard.Status == "approved"
	})
	if p.WebHost != nil && canvasSessionChanged(p.snapshot, snapshot) {
		p.WebHost.Reset()
	}
	p.bind(snapshot)
	for _, gone := range change.Retired {
		for key, entry := range p.drafts {
			if gone.Matches(key.gateway, entry.sessionKey, key.chat) {
				closeDraftAttachments(entry.attachments)
				delete(p.drafts, key)
			}
		}
		for key := range p.modelState.sessions {
			if gone.Matches(key.gateway, "", key.chat) {
				delete(p.modelState.sessions, key)
				delete(p.modelState.sessionMutGen, key)
			}
		}
	}
	p.snapshot = snapshot
	p.sidebarGateway, p.sidebarSelected, p.sidebarSessions = p.store.ChatSessions()
	p.sidebarReady = true
	p.syncSpeech(snapshot)
	if snapshot.ChatError == nil {
		p.ui.dismissedChatErr = ""
	}
	p.syncCards(snapshot)
	p.syncApprovals(snapshot)
	p.ui.rows = p.timelineRows(snapshot)
	p.pruneConversationUI(snapshot)
	p.media.sync(p, snapshot)
}

// pruneConversationUI drops transient row caches for cleared, deleted, or
// evicted messages so full assistant texts and tool states do not accumulate.
func (p *Pane) pruneConversationUI(snapshot store.Snapshot) {
	if len(snapshot.Messages) == 0 {
		clear(p.ui.sources)
		clear(p.ui.thoughts)
		clear(p.ui.tools)
		clear(p.ui.expandedTurns)
		clear(p.ui.failovers)
		return
	}
	if len(p.ui.sources) == 0 && len(p.ui.thoughts) == 0 && len(p.ui.tools) == 0 &&
		len(p.ui.expandedTurns) == 0 && len(p.ui.failovers) == 0 {
		return
	}
	liveKeys := make(map[any]struct{}, len(snapshot.Messages))
	// Hidden rows are still in the conversation. Retain their own tool and
	// reasoning disclosures while the enclosing turn is closed.
	for i, m := range snapshot.Messages {
		if m.ID != "" {
			liveKeys[m.ID] = struct{}{}
		} else {
			liveKeys[i] = struct{}{}
		}
	}
	for k := range p.ui.sources {
		if _, ok := liveKeys[k]; !ok {
			delete(p.ui.sources, k)
		}
	}
	for k := range p.ui.thoughts {
		if _, ok := liveKeys[k]; !ok {
			delete(p.ui.thoughts, k)
		}
	}
	for k := range p.ui.tools {
		if _, ok := liveKeys[k]; !ok {
			delete(p.ui.tools, k)
		}
	}
	for k := range p.ui.failovers {
		if _, ok := liveKeys[k]; !ok {
			delete(p.ui.failovers, k)
		}
	}
	for _, row := range p.ui.rows {
		if row.header != nil && row.header.expandable {
			liveKeys[row.header.key] = struct{}{}
		}
	}
	for k := range p.ui.expandedTurns {
		if _, ok := liveKeys[k]; !ok {
			delete(p.ui.expandedTurns, k)
		}
	}
}

func canvasSessionChanged(old, next store.Snapshot) bool {
	return old.ActiveGatewayID != next.ActiveGatewayID || old.ActiveSession.ChatID != next.ActiveSession.ChatID || old.ActiveSession.Key != next.ActiveSession.Key || len(old.Messages) > 0 && len(next.Messages) == 0
}

func (p *Pane) bind(snapshot store.Snapshot) {
	key := conversation{snapshot.ActiveGatewayID, snapshot.ActiveSession.ChatID}
	// Installing the Gateway and opening its first chat are two separate
	// notifications. Do not move an offline draft into the intermediate state.
	if p.connecting && key.chat == "" {
		return
	}
	gateway := snapshot.ActiveConnection
	gwChanged := p.gateway != gateway
	epochChanged := !gwChanged && p.settingsEpoch != snapshot.SettingsEpoch
	if gwChanged {
		p.CancelVoice()
		p.viewer.Close()
		p.media.clear()
		p.gateway = gateway
		p.settingsEpoch = snapshot.SettingsEpoch
		p.modelState.resetForGateway()
		p.refresh(true)
	} else if epochChanged {
		p.settingsEpoch = snapshot.SettingsEpoch
		p.refresh(false)
	}
	keyChanged := key != p.current
	if keyChanged {
		p.dismissMobileOverlay()
		p.CancelVoice()
		p.reviewToken = ""
		p.slots, p.approvalSlotsState = composer.SlotState{}, composer.SlotState{}
		p.viewer.Close()
		if d := p.input.Draft(); len(d) > 0 || p.input.quote != "" || len(p.input.attachments) > 0 || p.input.sending || len(p.input.attachmentLoads) > 0 {
			line, _, _ := strings.Cut(strings.TrimSpace(d.String()), "\n")
			if line == "" {
				line, _, _ = strings.Cut(p.input.quote, "\n")
			}
			if line == "" && len(p.input.attachments) > 0 {
				line = p.input.attachments[0].Filename
			}
			p.input.title = textutil.TruncateRunes(line, 48)
			p.drafts[p.current] = p.input
		}
		p.input = p.drafts[key]
		delete(p.drafts, key)
		if p.input == nil {
			p.input = &draft{Composer: p.catalog.editor(key.gateway)}
			// A draft started before connecting contains only literal text.
			if p.current.gateway == "" && p.drafts[p.current] != nil {
				p.input.Restore(p.drafts[p.current].Draft())
				delete(p.drafts, p.current)
			}
		}
		p.input.sessionKey = snapshot.ActiveSession.Key
		p.current = key
		p.closeSentPreviews()
		p.ui = newConversationUI()
		p.media.clear()
	} else {
		p.input.sessionKey = snapshot.ActiveSession.Key
	}
	if gwChanged || epochChanged {
		p.refreshModelState()
	} else if keyChanged {
		p.refreshSessionModelSettings()
	}
}

// Keep state across list virtualization but release retired instances even
// when the last card disappears and the timeline is no longer built.
func (p *Pane) syncCards(snapshot store.Snapshot) {
	for _, m := range snapshot.Messages {
		card := m.Surface
		if card == nil {
			continue
		}
		id := card.SurfaceID
		state := p.ui.surfaces[id]
		if state == nil {
			state = &native.State{}
			p.ui.surfaces[id] = state
		}
		state.Update(card)
	}
	for id := range p.ui.surfaces {
		if snapshot.SurfaceRetired(id) {
			delete(p.ui.surfaces, id)
			if p.WebHost != nil {
				p.WebHost.Prune(id)
			}
		}
	}
}

func (p *Pane) inputHistory() []composer.Draft {
	var history []composer.Draft
	for _, m := range slices.Backward(p.snapshot.Messages) {
		if m.Kind != "user" {
			continue
		}
		sent, local := p.ui.sent[m.ID]
		d := sent.text
		if !local {
			_, text := protocol.SplitQuote(m.Text)
			d = composer.Draft{{Text: text}}
		}
		if strings.TrimSpace(d.String()) != "" {
			history = append(history, d)
		}
	}
	return history
}

func (p *Pane) send(l locales.Messages) {
	p.ui.dismissedChatErr = ""
	input := p.input
	d := input.Draft()
	text, err := p.catalog.prompt(input.Composer, d, input.quote, l)
	if err != nil {
		input.setProblem(err.Error())
		return
	}
	sess := p.activeSessionSettings()
	if len(input.attachments) == 0 {
		id, err := p.store.SendChatRequest(client.ChatRequest{
			Content:       text,
			ModelID:       sess.ModelID,
			ThinkingLevel: sess.ThinkingLevel,
		})
		p.finishSend(input, d, store.Result[string]{Value: id, Err: err}, l)
		return
	}
	input.sending = true
	input.setProblem("")
	files := make([]protocol.Attachment, len(input.attachments))
	for i, file := range input.attachments {
		files[i] = file.Attachment
	}
	result := p.store.SendChatRequestAsync(client.ChatRequest{
		Content:       text,
		Attachments:   files,
		ModelID:       sess.ModelID,
		ThinkingLevel: sess.ThinkingLevel,
	})
	go func() {
		r := <-result
		p.dispatch(func() {
			if p.ctx.Err() == nil {
				p.finishSend(input, d, r, l)
			}
		})
	}()
}

func (p *Pane) finishSend(input *draft, d composer.Draft, result store.Result[string], l locales.Messages) {
	input.sending = false
	switch {
	case errors.Is(result.Err, client.ErrChatFrameTooLarge):
		input.setProblem(l.ChatAttachmentsTooLarge())
	case result.Err != nil:
		input.setProblem(l.ComposerSendFailed())
	default:
		input.setProblem("")
		input.Restore(nil)
		if p.input == input {
			// A preview loader can capture a multi-megabyte data URL. Keep
			// only the small thumbnail and bind the loader to the live row.
			previews := input.previews()
			for i := range previews {
				previews[i].Load = nil
			}
			p.ui.sent[result.Value] = sentMessage{text: d, quote: input.quote, previews: previews}
			p.jumpToBottom()
		} else {
			closeDraftAttachments(input.attachments)
		}
		input.quote = ""
		input.attachments = nil
	}
}

// chatColumn keeps messages and the composer aligned without narrowing the scroll area.
func chatColumn(c *ui.Context, narrow bool) ui.Element {
	t := c.Theme()
	gutter := t.Space(4)
	col := ui.Column(c).FillWidth()
	if !narrow {
		col.MaxWidth(t.Rem(62) + 2*gutter).AlignSelf(ui.Center)
		gutter += t.Space(3)
	}
	return col.PaddingX(gutter)
}

func (p *Pane) View(c *ui.Context, palette theme.Palette, narrow bool) {
	p.frameNow = c.Now()
	snapshot := p.snapshot
	t, l := c.Theme(), locales.In(c.Locale())
	input := p.input
	connected := p.gateway.Available()
	desktop := !p.phone
	needsModel, mayConfigure := false, false
	for _, g := range snapshot.Gateways {
		if g.ID == snapshot.ActiveGatewayID {
			needsModel, mayConfigure = g.Info.NeedsModel, g.Info.CanManageSettings
			break
		}
	}
	canAttach := snapshot.CanSend && !p.connecting && !input.sending && p.recording == nil
	loadingAttachments := len(input.attachmentLoads) > 0
	if input.problem != "" && input.Version() != input.problemVersion {
		input.setProblem("")
	}
	for _, s := range p.catalog {
		s.localize(connected, l)
	}
	var bottom, tail, offset float32
	if p.FloatingComposer {
		_, _, inset, _ := c.SafeArea()
		gap := t.Space(2)
		bottom = gap
		if inset <= 120 {
			_, home := iosnav.DrawerInsets(0, inset)
			bottom = max(gap, home+58-inset)
		}
		// MyGo reserves the final keyboard inset immediately. Only move the
		// floating editor while UIKit travels there, leaving list layout stable.
		if p.KeyboardEdge > 0 {
			offset = inset + bottom - (p.KeyboardEdge + gap)
		}
		tail = bottom + max(52, p.composerBounds.Bounds(c).H)
	}
	if len(snapshot.Messages) > 0 || snapshot.HistoryBefore > 0 || snapshot.Typing || snapshot.Usage.Compacting {
		p.timeline(c, snapshot, l, narrow, tail)
	} else {
		p.ui.bottomScroll.stop()
		chatColumn(c, narrow).Grow(1).MinHeight(0).Center().Gap(t.Space(3)).Clip().Children(func() {
			switch {
			case p.connecting || snapshot.ChatLoading:
				ui.Text(c, l.ChatLoadingHistory()).TextColor(palette.TextMuted).Role(ui.RoleStatus)
			case snapshot.HistoryFailed:
				ui.Text(c, l.ChatHistoryFailed()).TextColor(t.Danger)
				if ui.Button(c, l.ChatRetry()).Clicked() {
					p.store.RetryHistory()
				}
			default:
				if needsModel && !mayConfigure {
					ui.Text(c, l.PrefReadOnlyChat()).Bold().FontSize(t.Rem(1.1)).TextColor(palette.TextMuted)
				} else if needsModel && p.OpenModelSettings != nil {
					ui.Text(c, l.PrefNoChat()).Bold().FontSize(t.Rem(1.15))
					if ui.PrimaryButton(c, l.PrefChooseModel()).Clicked() {
						p.OpenModelSettings()
					}
				} else {
					ui.Text(c, l.ChatReady()).Bold().FontSize(t.Rem(1.25))
				}
			}
			if !desktop && !connected && !p.connecting {
				if ui.Button(c, l.ChatPair()).Clicked() {
					p.pairing = true
				}
			}
		})
	}
	// Showing the scroll-to-bottom button must not remount the editor and
	// take keyboard focus from a disclosure in the timeline.
	composerBox := chatColumn(c.Key("composer"), narrow).OnUnmount(func() {
		p.CancelVoice()
		p.PauseMedia()
	}).Gap(t.Space(2))
	if p.FloatingComposer {
		previous := p.composerBounds.Bounds(c).H
		svc := c.Services()
		composerBox.Bind(&p.composerBounds).Absolute().Left(0).Bottom(bottom).Translate(0, offset).Draw(func(_ *ui.Painter, r ui.Rect) {
			// Quotes, previews and wrapping change the space needed by the
			// last row. Rebuild once the new height has been committed.
			if r.H != previous {
				svc.Invalidate()
			}
		})
	} else {
		composerBox.MarginTop(t.Space(2))
	}
	composerBox.Children(func() {
		switch {
		case needsModel && len(snapshot.Messages) > 0 && !mayConfigure:
			ui.Text(c, l.PrefReadOnlyChat()).TextColor(palette.TextMuted)
		case needsModel && len(snapshot.Messages) > 0 && p.OpenModelSettings != nil:
			if ui.Button(c, l.PrefNoChat()).Clicked() {
				p.OpenModelSettings()
			}
		case input.problem != "":
			ui.Text(c, input.problem).TextColor(t.Danger).FontSize(t.Rem(.9)).FillWidth()
		case errors.Is(snapshot.CardError, store.ErrStaleAction):
			ui.Text(c, l.ChatCardExpired()).TextColor(t.Danger).Role(ui.RoleStatus)
		case snapshot.CardError != nil:
			ui.Text(c, l.ChatCardUnavailable()).TextColor(t.Danger).Role(ui.RoleStatus)
		case p.connectFailed:
			ui.Row(c).FillWidth().Gap(t.Space(2)).AlignItems(ui.Center).Children(func() {
				ui.Text(c, l.ChatConnectFailed()).TextColor(t.Danger).FontSize(t.Rem(.9)).Grow(1).MinWidth(0)
				if ui.Button(c, l.ChatRetry()).Disabled(p.connecting).Clicked() {
					p.Start()
				}
			})
		case snapshot.HistoryFailed && (len(snapshot.Messages) > 0 || snapshot.HistoryBefore > 0):
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(t.Space(2)).Children(func() {
				ui.Text(c, l.ChatHistoryFailed()).Grow(1).TextColor(t.Danger)
				if message.ActionFocus(ui.Button(c, l.ChatRetry())).Clicked() {
					p.store.RetryHistory()
				}
			})
		case connected && !snapshot.ChatLoading && !snapshot.CanSend:
			ui.Text(c, l.ChatReadOnly()).TextColor(palette.TextMuted)
		case snapshot.CanSend && !snapshot.ChatConnected:
			ui.Text(c, l.ChatReconnecting()).TextColor(palette.TextMuted)
		case snapshot.ChatError != nil && !snapshot.HistoryFailed && snapshot.ChatError.Error() != p.ui.dismissedChatErr:
			errMsg := snapshot.ChatError.Error()
			if message.ErrorBanner(c, errMsg, l.ChatDismissError()) {
				p.ui.dismissedChatErr = errMsg
			}
		}
		pending := p.approvalSlots(c, l)
		p.approvalSlotsState.View(c, p.phone, pending)
		if pending.Key == "" && p.ComposerSlots != nil {
			p.slots.View(c, p.phone, p.ComposerSlots(c))
		}
		var stop func(float32)
		if snapshot.Typing && p.recording == nil {
			stop = func(size float32) { p.stopButton(c, l, size) }
		}
		var content func(float32)
		if p.recording != nil {
			content = func(height float32) { p.recordingWaveform(c, l, height) }
		}
		if !connected || needsModel || p.recording != nil {
			p.modelState.picker.Open = false
		}
		if input.View(c, composer.Options{
			History:       p.inputHistory,
			Glass:         p.ComposerGlass,
			FloatingGlass: p.FloatingComposer,
			DrawerDepth:   p.DrawerDepth,
			Inline:       p.FloatingComposer && p.recording == nil && (p.speech == nil || !p.speech.open),
			KeepExpanded: p.modelState.picker.Open,
			Label:       l.ComposerLabel(), Placeholder: l.ComposerHint(), EmptyText: l.ComposerEmpty(), SubmitLabel: l.ComposerSend(),
			Content:        content,
			TrailingAction: stop,
			Compact:        narrow, CanSubmit: !needsModel && canAttach && !loadingAttachments, ReadOnly: input.sending || p.recording != nil,
			AutoFocus: desktop, EnterSends: desktop && !p.ModifierSend, HasAttachments: len(input.attachments) > 0,
			Quote: func() {
				if input.quote != "" {
					quoteView(c, input.quote, input, false, l)
				}
			},
			Preview: func() { input.attachmentPreviews(c, l, p.openAttachment) },
			LeadingAction: func(size float32) {
				p.attachmentButton(c, l, size, !canAttach || loadingAttachments)
				if connected && !needsModel && p.recording == nil && (!p.FloatingComposer || input.Focused(c) || len(input.Draft()) > 0 || p.modelState.picker.Open) {
					p.modelPickerControl(c, palette, l, narrow)
				}
			},
			TrailingMeta: func(size float32) {
				if p.recording != nil {
					p.recordingControls(c, l, size)
					return
				}
				// On small phones the expanded download needs the context meter's slot.
				if w, _ := c.Size(); w >= t.Rem(25) || p.speech == nil || !p.speech.open || !p.speech.busy || !speechDownloading(&p.speech.status.AudioModel) {
					p.contextUsageRing(c, snapshot.Usage, size, l)
				}
				if p.record != nil && connected && (p.speech != nil || canAttach && !loadingAttachments && !snapshot.Typing) {
					p.speechButton(c, l, size)
				}
			},
			OnPaste: func(svc ui.Services) bool { return canAttach && p.pasteAttachments(svc, input, l) },
		}) {
			p.send(l)
		}
	})
	p.approvalDialog(c, l)
	p.viewer.View(c, attachment.ViewerLabels{
		Title: l.ChatPreviewTitle(), Close: l.ChatPreviewClose(), Copy: l.ChatPreviewCopy(),
		Copied: l.ChatPreviewCopied(), Save: l.ChatSaveFile(), Loading: l.ChatPreviewLoading(), Unavailable: l.ChatPreviewUnavailable(),
		Video: videoControlsLabels(l),
	})
	p.handleFavoriteShortcuts(c, l)
	if !desktop {
		p.mobileMessageSheet(c, l)
		p.pairDialog(c, l)
	}
	p.flushToasts(c)
}

func (p *Pane) openAttachment(item attachment.Preview) {
	p.media.pauseVideos()
	p.viewer.Show(p.ctx, item, p.dispatch)
}

func (p *Pane) jumpToBottom() {
	p.ui.bottomScroll.stop()
	p.ui.list.ScrollToEnd()
}

func (p *Pane) scrollToBottom(c *ui.Context) {
	if c.Preferences().ReduceMotion {
		p.jumpToBottom()
		return
	}
	p.ui.bottomScroll.begin(c.Now())
	// Nudge the tracked offset by 1 ULP so TrackScroll's adoptScroll clears
	// any residual mouse-wheel glide before the next frame runs.
	if p.ui.scroll.Y < p.ui.scroll.MaxY {
		p.ui.scroll.Y = math.Nextafter32(p.ui.scroll.Y, p.ui.scroll.MaxY)
	}
	c.AnimationFrame()
}

// stepBottomScroll advances a smooth scroll-to-bottom glide in remaining-distance
// space so virtualized list height re-measurements and streaming updates never
// jump backward or fall short of the end.
func (p *Pane) stepBottomScroll(c *ui.Context) {
	b := &p.ui.bottomScroll
	if !b.active {
		return
	}
	if p.ui.list.AtEnd() {
		b.stop()
		return
	}
	if b.hasCommitted && p.ui.scroll.Y < b.committedY-2 {
		b.stop()
		return
	}
	if c.Preferences().ReduceMotion {
		p.jumpToBottom()
		return
	}
	elapsed := c.Now().Sub(b.start)
	if elapsed <= 0 {
		c.AnimationFrame()
		return
	}
	if elapsed >= scrollToBottomGlide.Duration {
		p.jumpToBottom()
		return
	}
	remaining := float64(p.ui.scroll.MaxY) - float64(p.ui.scroll.Y)
	if remaining <= 0.5 {
		p.jumpToBottom()
		return
	}
	u := float32(elapsed.Seconds() / scrollToBottomGlide.Duration.Seconds())
	progress := float64(scrollToBottomGlide.Ease(u))
	if progress > b.progress {
		denom := 1 - b.progress
		step := remaining
		if denom > 1e-6 {
			step = remaining * (progress - b.progress) / denom
		}
		b.progress = progress
		b.hasCommitted = false
		next := float64(p.ui.scroll.Y) + step
		if next >= float64(p.ui.scroll.MaxY)-0.5 {
			p.jumpToBottom()
			return
		}
		p.ui.scroll.Y = float32(next)
	}
	c.AnimationFrame()
}

type earlierRow struct{ before int }

func (p *Pane) timeline(c *ui.Context, s store.Snapshot, l locales.Messages, narrow bool, tail float32) {
	t := c.Theme()
	p.stepBottomScroll(c)
	// Reuse the projection across clock ticks, scrolling and animations.
	// Pending approvals can expire without a store event.
	if p.ui.rows == nil || len(p.approvals) > 0 {
		p.ui.rows = p.timelineRows(s)
	}
	visible := p.ui.rows
	rows := len(visible)
	if rows == 0 && s.HistoryBefore > 0 {
		rows = 1
	}
	compactingIdx := -1
	if s.Usage.Compacting {
		compactingIdx = rows
		rows++
	}
	p.ui.list.Key = func(i int) any {
		if i == compactingIdx {
			return compactingRow{}
		}
		if len(visible) == 0 {
			return earlierRow{before: s.HistoryBefore}
		}
		if header := visible[i].header; header != nil {
			return header.key
		}
		if id := visible[i].message.ID; id != "" {
			return id
		}
		return i
	}
	row := func(i int) {
		// The top row keeps its message key while the previous page loads.
		// A separate button row would disappear with the scroll anchor.
		if i == 0 && s.HistoryBefore > 0 {
			ui.Row(c.Key("earlier")).FillWidth().Justify(ui.Center).MarginBottom(t.Space(2)).Children(func() {
				if s.HistoryBusy {
					ui.Text(c, l.ChatLoadingHistory()).Role(ui.RoleStatus).TextColor(t.TextMuted)
					return
				}
				if message.ActionFocus(ui.Button(c, l.ChatEarlierMessages())).Clicked() {
					p.store.LoadEarlierHistory()
				}
			})
			if len(visible) == 0 {
				return
			}
		}
		if i == compactingIdx {
			message.CompactionDivider(c, l.ChatCompacting())
			return
		}
		item := visible[i]
		if item.header != nil {
			p.renderTurnHeader(c, item.header, s.WorkingSince, l)
		} else {
			showActions := !p.phone && (item.message.Kind != "user" || narrow || i == len(visible)-1)
			p.messageRow(c, item, p.ui.list.Key(i), s.Typing, showActions, l)
		}
		if item.waiting {
			loading.LinearDots(c.Key("reply-loading"), loading.Options{Size: t.Space(7), Color: t.TextMuted}).
				Label(l.ChatWaitingForReply()).MarginStart(t.Space(1)).MarginTop(t.Space(1.5))
		}
	}
	top, _, covered, _ := c.SafeArea()
	list := ui.List(c, &p.ui.list, rows).TrackScroll(&p.ui.scroll)
	if p.ui.bottomScroll.active {
		list.HandleInput(func(ev ui.InputEvent) bool {
			if ev.Kind == ui.InputScroll {
				if ev.Momentum {
					return true
				}
				p.ui.bottomScroll.stop()
			}
			return false
		}).ObserveInput(func(ev ui.InputEvent) {
			switch ev.Kind {
			case ui.InputPointerDown, ui.InputKeyDown:
				p.ui.bottomScroll.stop()
			}
		}).Draw(func(_ *ui.Painter, _ ui.Rect) {
			if p.ui.bottomScroll.active {
				p.ui.bottomScroll.committedY = p.ui.scroll.Y
				p.ui.bottomScroll.hasCommitted = true
			}
		})
	}
	list.Grow(1).MinHeight(0).FillWidth().PaddingY(t.Space(2)).Rows(func(lr ui.ListRow) {
		i := lr.Index
		col := chatColumn(lr.Context, narrow)
		// Let the first message clear the floating button at the start of
		// history. This space scrolls away with the row, not the viewport.
		if i == 0 && p.FloatingComposer {
			col.PaddingTop(top + theme.CircleSize + t.Space(3))
		}
		if i+1 < rows {
			col.PaddingBottom(timelineGap(t, visible, i))
		} else if tail > 0 {
			col.PaddingBottom(tail + t.Space(2))
		}
		if p.phone && covered > 120 && i+1 == rows && i > 0 && i < len(visible) {
			// Mobile message actions live in the context menu. Keep enough room
			// below a collapsed work header for its opening line and two touch rows
			// when the keyboard is up, so expanding it preserves the scroll anchor.
			if heading := visible[i-1].header; heading != nil && heading.expandable && !heading.expanded {
				col.MinHeight(tail + t.Space(25))
			}
		}
		col.Children(func() { row(i) })
	})
	if p.FloatingComposer {
		// Extend the scroll viewport, not the buttons, under system chrome.
		// MyGo already extends a bottom-aligned list below the home indicator.
		list.MarginTop(-top)
		if top > 0 {
			// Fade scrolled rows behind the system clock and icons with a
			// plain gradient scrim. Masking the list itself forces CPU clip
			// masks and GPU pipeline stalls for every rounded card inside it.
			ui.Box(c.Key("timeline-status-fade")).Absolute().Left(0).Right(0).Top(-top).Height(top + t.Space(4)).
				PassThrough().LinearGradient(ui.LinearGradient{
				Angle: 180,
				Stops: []ui.GradientStop{
					{Color: t.Background.Alpha(.96), At: 0},
					{Color: t.Background.Alpha(.82), At: .62},
					{Color: t.Background.Alpha(0), At: 1},
				},
			})
		}
		// Anchor the edge blur and fade to the floating controls. A taller
		// draft must not extend the frosted area farther up the message history.
		_, home := iosnav.DrawerInsets(0, covered)
		under, height := covered, home+116
		if covered > 120 {
			// The keyboard replaces the tab strip.
			under, height = 0, 72
		}
		// Use a single-pass backdrop blur feathered by a stationary clip mask
		// (cached across scroll frames) instead of multi-level progressive blur.
		ui.Box(c.Key("timeline-bottom-blur")).Absolute().Left(0).Right(0).Bottom(-under).Height(height).
			PassThrough().
			MaskLinearGradient(ui.LinearGradient{
				Angle: 180, From: ui.Transparent, To: ui.RGB(0, 0, 0), Start: .05, End: .62,
			}).
			Material(glass.Blur{Radius: 22})
		ui.Box(c.Key("timeline-bottom-fade")).Absolute().Left(0).Right(0).Bottom(-under).Height(height).
			PassThrough().LinearGradient(ui.LinearGradient{
			Angle: 180,
			Stops: []ui.GradientStop{
				{Color: t.Background.Alpha(0), At: 0},
				{Color: t.Background.Alpha(.42), At: .48},
				{Color: t.Background.Alpha(.78), At: .88},
			},
		})
	}
	first, last := p.ui.list.Visible()
	p.media.showImages(p, visible, first, last)
	p.media.showVideos(p, visible, first, last)
	p.media.settleVideoPosters()
	if !p.ui.list.AtEnd() && !p.ui.bottomScroll.active {
		label := l.ChatScrollToBottom()
		button := message.ActionFocus(ui.Button(c.Key("scroll-to-bottom"), "").Label(label).Tooltip(label)).
			AttachTo(list, ui.AnchorBottom, ui.AnchorBottom).Bottom(tail+t.Space(2)).
			Size(theme.CircleSize, theme.CircleSize).Padding(0).Radius(theme.PillRadius).Center().
			Transition(ui.ElementTransition{
				Animation: &scrollToBottomFade,
				Colors:    true,
				Enter:     &ui.Motion{Y: 8, Scale: 0.9},
				Exit:      &ui.Motion{Y: 8, Scale: 0.9},
			})
		pose := ui.Pose{}
		if button.Pressed() {
			pose = ui.Pose{Scale: 0.92}
		}
		button.AnimatePose(pose, scrollToBottomPress)
		button.Children(func() { icons.Draw(c, "arrow-down", t.Space(5), t.Text) })
		if button.Clicked() {
			p.scrollToBottom(c)
		}
	}
}

// The column owns its trailing space so a disclosure can add virtual rows
// below it without changing the top edge of the row being read.
func timelineGap(t *ui.Theme, rows []timelineRow, i int) float32 {
	if i >= len(rows) { // history control before a live status
		return t.Space(2)
	}
	if rows[i].header != nil {
		return t.Space(1.5)
	}
	if rows[i].footer != nil {
		return t.Space(4)
	}
	next := ""
	if i+1 < len(rows) && rows[i+1].message != nil {
		next = rows[i+1].message.Kind
	}
	m := rows[i].message
	switch m.Kind {
	case "thought", "tool", "approval":
		if next == "thought" || next == "tool" || next == "approval" {
			return 0
		}
	case "user":
		if next == "user" {
			return t.Space(1)
		}
		return t.Space(2.5)
	}
	return t.Space(2)
}

// MyGo expresses Markdown spacing in ems, relative to the text it renders.
func chatMarkdownOptions() markdown.Options {
	style := &markdown.Theme{BlockSpacing: .65, ItemSpacing: .25, ListIndent: 1.25}
	for i := range style.Headings {
		style.Headings[i].Top, style.Headings[i].Bottom = 1.25, .5
	}
	return markdown.Options{Theme: style}
}

func messageMarkdown(c *ui.Context, text string, done bool, options *markdown.Options) ui.Element {
	if done {
		return markdown.View(c, text, options)
	}
	return markdown.Stream(c, text, options)
}
