package modelpicker

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/navigation"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	"github.com/sipeed/picoclaw/pkg/controlapi/protocol"
)

func sampleFixtures() ([]protocol.AccountView, []protocol.ModelView) {
	accounts := []protocol.AccountView{
		{ProviderAccount: protocol.ProviderAccount{ID: "p-openai", Name: "OpenAI", Protocol: "openai", APIBase: "https://api.openai.com/v1"}, Configured: true},
		{ProviderAccount: protocol.ProviderAccount{ID: "p-anthropic", Name: "Anthropic", Protocol: "anthropic", APIBase: "https://api.anthropic.com"}, Configured: true},
	}
	models := []protocol.ModelView{
		{
			RegisteredModel: protocol.RegisteredModel{ID: "m-gpt", ProviderID: "p-openai", UpstreamID: "gpt-5", Name: "GPT-5", Enabled: true},
			ProviderName:    "OpenAI",
			Protocol:        "openai",
			Eligible:        []string{protocol.PurposeChat, protocol.PurposeVision},
			ParameterRules: map[string]protocol.ParameterRule{
				"thinking_level": {Choices: []string{"low", "medium", "high", "xhigh"}},
			},
		},
		{
			RegisteredModel: protocol.RegisteredModel{ID: "m-claude", ProviderID: "p-anthropic", UpstreamID: "claude-sonnet-4", Name: "Claude Sonnet", Enabled: true},
			ProviderName:    "Anthropic",
			Protocol:        "anthropic",
			Eligible:        []string{protocol.PurposeChat},
			ParameterRules: map[string]protocol.ParameterRule{
				"thinking_level": {Choices: []string{"low", "medium", "high", "adaptive"}},
			},
		},
		{
			RegisteredModel: protocol.RegisteredModel{ID: "m-vision", ProviderID: "p-openai", UpstreamID: "gpt-vision", Name: "Vision Only", Enabled: true},
			ProviderName:    "OpenAI",
			Protocol:        "openai",
			Eligible:        []string{protocol.PurposeVision},
		},
	}
	return accounts, models
}

func clickRect(tt *ui.Tester, r ui.Rect) {
	tt.ClickAt(r.X+r.W/2, r.Y+r.H/2)
	tt.Frame()
}

func TestChatModeSelectionThinkingAndSecurity(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	selectedModel := "m-gpt"
	selectedThink := "medium"
	selectedSec := protocol.SecurityPolicyDefault
	favorites := []string{"m-gpt"}

	_, darkPal := theme.Build(true)
	view := func(c *ui.Context) {
		ui.Box(c).Fill().Padding(20).Children(func() {
			state.View(c, Options{
				Features:          ChatFeatures(),
				Palette:           darkPal,
				Accounts:          accounts,
				Models:            models,
				Purpose:           protocol.PurposeChat,
				SelectedModelID:   selectedModel,
				SelectedThinking:  selectedThink,
				SecurityPolicy:    selectedSec,
				CanManageSecurity: true,
				Favorites:         favorites,
				OnSelectModel:     func(id string) { selectedModel = id },
				OnSelectThinking:  func(level string) { selectedThink = level },
				OnSelectSecurity:  func(pol string) { selectedSec = pol },
				OnToggleFavorite: func(id string) {
					favorites = append(favorites, id)
				},
			})
		})
	}

	tt := ui.NewTester(view, 800, 560)
	tt.Frame()

	// Open popover via trigger button.
	trigger, ok := tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected trigger button showing GPT-5")
	}
	clickRect(tt, trigger)
	if !state.Open {
		t.Fatal("expected popover to open on click")
	}

	// Thinking Level panel and Security footer should be visible in chat mode.
	if _, ok := tt.Find("Thinking Level"); !ok {
		t.Fatal("expected Thinking Level header in chat mode")
	}
	highBtn, ok := tt.Find("High")
	if !ok {
		t.Fatal("expected High thinking option")
	}
	clickRect(tt, highBtn)
	if selectedThink != "high" {
		t.Fatalf("selectedThink = %q, want high", selectedThink)
	}

	// Switch provider filter to Anthropic on the left rail and pick Claude Sonnet.
	anthropicBtn, ok := tt.Find("Anthropic")
	if !ok {
		t.Fatal("expected Anthropic provider icon button on rail")
	}
	clickRect(tt, anthropicBtn)
	claudeBtn, ok := tt.Find("Claude Sonnet")
	if !ok {
		t.Fatal("expected Claude Sonnet after filtering by Anthropic")
	}
	clickRect(tt, claudeBtn)
	if selectedModel != "m-claude" {
		t.Fatalf("selectedModel = %q, want m-claude", selectedModel)
	}

	// Open security footer and select Full access from the floating segmented card.
	secBtn, ok := tt.Find("Default guard")
	if !ok {
		t.Fatal("expected Default guard footer button")
	}
	clickRect(tt, secBtn)
	if !state.securityOpen {
		t.Fatal("expected floating security card to open")
	}
	fullBtn, ok := tt.AccessByRole(ui.RoleButton, "Full access")
	if !ok {
		t.Fatalf("expected Full access segmented button, got texts=%v", tt.Texts())
	}
	if err := tt.Click("Full access"); err != nil {
		t.Fatalf("tt.Click(Full access): %v", err)
	}
	tt.Frame()
	if selectedSec != protocol.SecurityPolicyFullAccess {
		t.Fatalf("selectedSec = %q, want %q (open=%v secOpen=%v fullBtn=%+v)", selectedSec, protocol.SecurityPolicyFullAccess, state.Open, state.securityOpen, fullBtn)
	}
}

func TestSettingsModeHidesThinkingAndSecurityAndFiltersPurpose(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	selectedModel := "m-vision"

	_, lightPal := theme.Build(false)
	view := func(c *ui.Context) {
		ui.Box(c).Fill().Padding(20).Children(func() {
			state.View(c, Options{
				Features:           SettingsFeatures(true),
				Palette:            lightPal,
				Accounts:           accounts,
				Models:             models,
				Purpose:            protocol.PurposeVision,
				SelectedModelID:    selectedModel,
				CloseOnModelSelect: true,
				OnSelectModel:      func(id string) { selectedModel = id },
			})
		})
	}

	tt := ui.NewTester(view, 760, 530)
	tt.Frame()
	trigger, ok := tt.Find("Vision Only")
	if !ok {
		t.Fatal("expected trigger button showing Vision Only")
	}
	clickRect(tt, trigger)

	if _, ok := tt.Find("Thinking Level"); ok {
		t.Fatal("settings mode must hide Thinking Level panel")
	}
	if _, ok := tt.Find("Default guard"); ok {
		t.Fatal("settings mode must hide Security policy footer")
	}
	if _, ok := tt.Find("Claude Sonnet"); ok {
		t.Fatal("vision picker must filter out non-vision models")
	}
	gptRow, ok := tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected eligible vision model GPT-5")
	}
	clickRect(tt, gptRow)
	if selectedModel != "m-gpt" {
		t.Fatalf("selectedModel = %q, want m-gpt", selectedModel)
	}
	if state.Open {
		t.Fatal("expected popover to close after selection in settings mode")
	}

	// Reopen popover: conditional bottom action bar offers Clear selection.
	trigger, ok = tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected trigger button showing GPT-5")
	}
	clickRect(tt, trigger)
	clearBtn, ok := tt.AccessByRole(ui.RoleButton, "Clear selection")
	if !ok {
		t.Fatal("expected Clear selection action in popover footer when a model is selected")
	}
	clickRect(tt, clearBtn.Bounds)
	if selectedModel != "" {
		t.Fatalf("selectedModel = %q, want empty after clear", selectedModel)
	}
	if state.Open {
		t.Fatal("expected popover to close after clearing")
	}

	// Reopen while unset: footer action bar must stay hidden.
	emptyTrigger, ok := tt.AccessByRole(ui.RolePopUpButton, "Select model")
	if !ok {
		t.Fatal("expected unset popup trigger")
	}
	clickRect(tt, emptyTrigger.Bounds)
	if _, ok := tt.AccessByRole(ui.RoleButton, "Clear selection"); ok {
		t.Fatal("clear footer must stay hidden when selection is empty")
	}
}

func TestCompactMobileLayout(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	selectedThink := "low"
	selectedSec := protocol.SecurityPolicyDefault
	_, darkPal := theme.Build(true)

	view := func(c *ui.Context) {
		ui.Box(c).Fill().Padding(12).Children(func() {
			state.View(c, Options{
				Features:          ChatFeatures(),
				Palette:           darkPal,
				Accounts:          accounts,
				Models:            models,
				Purpose:           protocol.PurposeChat,
				SelectedModelID:   "m-gpt",
				SelectedThinking:  selectedThink,
				SecurityPolicy:    selectedSec,
				CanManageSecurity: true,
				Compact:           true,
				OnSelectThinking:  func(level string) { selectedThink = level },
				OnSelectSecurity:  func(pol string) { selectedSec = pol },
			})
		})
	}

	tt := ui.NewTester(view, 390, 740)
	tt.Frame()
	trigger, ok := tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected trigger button on phone width")
	}
	clickRect(tt, trigger)
	tt.Advance(400 * time.Millisecond)
	tt.Frame()

	// Tap Thinking Level row in the Options card -> floating frosted menu opens.
	thinkRow, ok := tt.Find("Thinking Level")
	if !ok {
		t.Fatal("expected Thinking Level row in Options card")
	}
	clickRect(tt, thinkRow)
	highBtn, ok := tt.AccessByRole(ui.RoleButton, "High")
	if !ok {
		t.Fatal("expected High option in floating thinking menu")
	}
	clickRect(tt, highBtn.Bounds)
	if selectedThink != "high" {
		t.Fatalf("selectedThink = %q, want high", selectedThink)
	}

	// Tap Permissions row in the Options card -> floating frosted menu opens with descriptions.
	secRow, ok := tt.Find("Permissions")
	if !ok {
		t.Fatal("expected Permissions row in Options card")
	}
	clickRect(tt, secRow)
	fullBtn, ok := tt.AccessByRole(ui.RoleButton, "Full access")
	if !ok {
		t.Fatal("expected Full access option in floating permissions menu")
	}
	clickRect(tt, fullBtn.Bounds)
	if selectedSec != protocol.SecurityPolicyFullAccess {
		t.Fatalf("selectedSec = %q, want %q", selectedSec, protocol.SecurityPolicyFullAccess)
	}
}

func TestTouchTapOnBorderlessTriggerInsideFocusedEditor(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	var editorHandle ui.Handle
	text := ""
	_, darkPal := theme.Build(true)

	view := func(c *ui.Context) {
		ui.Column(c).Fill().Padding(16).Gap(8).Children(func() {
			ui.TextInput(c.Key("input"), &text).Bind(&editorHandle).Label("Message").FillWidth().Height(36)
			// Mirror iOS FloatingComposer gating: visible only while editor is focused or picker is open.
			if editorHandle.Focused(c) || state.Open {
				state.View(c, Options{
					Features:          ChatFeatures(),
					Palette:           darkPal,
					Accounts:          accounts,
					Models:            models,
					Purpose:           protocol.PurposeChat,
					SelectedModelID:   "m-gpt",
					SecurityPolicy:    protocol.SecurityPolicyDefault,
					CanManageSecurity: true,
					Compact:           true,
					BorderlessTrigger: true,
				})
			}
		})
	}

	tt := ui.NewTester(view, 390, 740)
	tt.UsePointer(ui.PointerTouch, 1)
	tt.Frame()

	inputRect, ok := tt.Find("Message")
	if !ok {
		t.Fatal("expected input field")
	}
	tt.FingerDown(inputRect.X+20, inputRect.Y+18)
	tt.FingerUp(inputRect.X+20, inputRect.Y+18)
	tt.Frame()

	trigger, ok := tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected model picker trigger after focusing editor")
	}
	tt.FingerDown(trigger.X+trigger.W/2, trigger.Y+trigger.H/2)
	tt.FingerUp(trigger.X+trigger.W/2, trigger.Y+trigger.H/2)
	tt.Frame()
	if !state.Open {
		t.Fatal("touch tap on borderless trigger must open popover without collapsing focused editor")
	}
}

func TestDesktopKeyboardNavigationAndIMERespect(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	selectedModel := "m-gpt"
	_, darkPal := theme.Build(true)

	view := func(c *ui.Context) {
		ui.Box(c).Fill().Padding(20).Children(func() {
			state.View(c, Options{
				Features:           ChatFeatures(),
				Palette:            darkPal,
				Accounts:           accounts,
				Models:             models,
				Purpose:            protocol.PurposeChat,
				SelectedModelID:    selectedModel,
				CloseOnModelSelect: true,
				OnSelectModel:      func(id string) { selectedModel = id },
			})
		})
	}

	tt := ui.NewTester(view, 800, 560)
	tt.Frame()
	trigger, ok := tt.Find("GPT-5")
	if !ok {
		t.Fatal("expected GPT-5 trigger")
	}
	clickRect(tt, trigger)
	if !state.Open {
		t.Fatal("expected popover to open")
	}

	// ArrowDown moves focus from GPT-5 (0) to Claude Sonnet (1).
	tt.Key(0, ui.KeyDown)
	tt.Frame()
	if state.focusedIdx != 1 {
		t.Fatalf("focusedIdx after KeyDown = %d, want 1", state.focusedIdx)
	}

	// IME composition must prevent Enter from prematurely selecting the model.
	tt.Compose("cl", 2)
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if selectedModel != "m-gpt" || !state.Open {
		t.Fatalf("Enter during IME composition selected model prematurely: selected=%q open=%v", selectedModel, state.Open)
	}
	tt.Compose("", 0)
	tt.Frame()

	// After IME composition ends, Enter selects the navigated model (Claude Sonnet).
	tt.Key(0, ui.KeyEnter)
	tt.Frame()
	if selectedModel != "m-claude" {
		t.Fatalf("selectedModel after KeyDown+Enter = %q, want m-claude", selectedModel)
	}
	if state.Open {
		t.Fatal("expected CloseOnModelSelect to close popover after Enter")
	}
}

func TestShortcutBadgesUseAllEligibleAndThinkingAutoResets(t *testing.T) {
	accounts, models := sampleFixtures()
	var state State
	selectedModel := "m-gpt"
	selectedThink := "high"
	favorites := []string{"m-gpt", "m-claude"}
	_, darkPal := theme.Build(true)

	view := func(c *ui.Context) {
		ui.Box(c).Fill().Padding(20).Children(func() {
			state.View(c, Options{
				Features:          ChatFeatures(),
				Labels:            Labels{ThinkingAuto: "Auto"},
				Palette:           darkPal,
				Accounts:          accounts,
				Models:            models,
				Purpose:           protocol.PurposeChat,
				SelectedModelID:   selectedModel,
				SelectedThinking:  selectedThink,
				EffectiveThinking: "medium",
				SecurityPolicy:    protocol.SecurityPolicyDefault,
				CanManageSecurity: true,
				Favorites:         favorites,
				OnSelectModel:     func(id string) { selectedModel = id },
				OnSelectThinking:  func(level string) { selectedThink = level },
			})
		})
	}

	tt := ui.NewTester(view, 800, 560)
	tt.Frame()
	trigger, _ := tt.Find("GPT-5")
	clickRect(tt, trigger)

	// Switch provider rail to Anthropic only: Claude Sonnet is #2 in favorites,
	// so its shortcut badge must remain FavoriteModelShortcuts[1], NOT shift to [0].
	anthropicBtn, ok := tt.Find("Anthropic")
	if !ok {
		t.Fatal("missing Anthropic rail button")
	}
	clickRect(tt, anthropicBtn)
	if !tt.HasText(navigation.FavoriteModelShortcuts[1].Text()) {
		t.Fatalf("expected Claude Sonnet to keep 2nd favorite badge %q, got texts=%v", navigation.FavoriteModelShortcuts[1].Text(), tt.Texts())
	}
	if tt.HasText(navigation.FavoriteModelShortcuts[0].Text()) {
		t.Fatalf("filtered view must not renumber 2nd favorite to %q", navigation.FavoriteModelShortcuts[0].Text())
	}

	// Thinking panel includes Auto ("") to reset override back to model default.
	autoBtn, ok := tt.AccessByRole(ui.RoleButton, "Auto")
	if !ok {
		t.Fatalf("expected Auto thinking button, got texts=%v", tt.Texts())
	}
	clickRect(tt, autoBtn.Bounds)
	if selectedThink != "" {
		t.Fatalf("selectedThink after clicking Auto = %q, want empty", selectedThink)
	}

	// Floating security card: Esc closes ONLY the security card while keeping the popover open.
	secBtn, _ := tt.Find("Default guard")
	clickRect(tt, secBtn)
	if !state.securityOpen {
		t.Fatal("expected floating security card to open")
	}
	tt.Key(0, ui.KeyEscape)
	tt.Frame()
	if state.securityOpen {
		t.Fatal("Escape did not close floating security card")
	}
	if !state.Open {
		t.Fatal("Escape closing security card should keep model picker popover open")
	}

	// Reopen security card and click outside inside popover -> closes only security card.
	secBtn, _ = tt.Find("Default guard")
	clickRect(tt, secBtn)
	if !state.securityOpen {
		t.Fatal("expected floating security card to reopen")
	}
	// Click near top-left of popover (on search area / outside security card).
	searchBox, ok := tt.Find("Search models...")
	if !ok {
		t.Fatal("expected search field")
	}
	clickRect(tt, searchBox)
	if state.securityOpen {
		t.Fatal("clicking outside floating security card did not dismiss it")
	}
	if !state.Open {
		t.Fatal("clicking outside security card inside popover should keep popover open")
	}
}

func TestManyProvidersScrollAndKeepAddButtonVisible(t *testing.T) {
	var accounts []protocol.AccountView
	var models []protocol.ModelView
	for i := range 10 {
		pid := fmt.Sprintf("p-%d", i)
		accounts = append(accounts, protocol.AccountView{
			ProviderAccount: protocol.ProviderAccount{ID: pid, Name: fmt.Sprintf("Provider %d", i), Protocol: "openai"},
			Configured:      true,
		})
		models = append(models, protocol.ModelView{
			RegisteredModel: protocol.RegisteredModel{ID: fmt.Sprintf("m-%d", i), ProviderID: pid, UpstreamID: fmt.Sprintf("model-%d", i), Name: fmt.Sprintf("Model %d", i), Enabled: true},
			ProviderName:    fmt.Sprintf("Provider %d", i),
			Protocol:        "openai",
			Eligible:        []string{protocol.PurposeChat},
		})
	}
	_, darkPal := theme.Build(true)

	for _, compact := range []bool{false, true} {
		name := "desktop"
		w, h := 800, 560
		if compact {
			name = "mobile"
			w, h = 390, 740
		}
		t.Run(name, func(t *testing.T) {
			var state State
			addClicked := false
			view := func(c *ui.Context) {
				ui.Box(c).Fill().Padding(16).Children(func() {
					state.View(c, Options{
						Features:        ChatFeatures(),
						Palette:         darkPal,
						Accounts:        accounts,
						Models:          models,
						Purpose:         protocol.PurposeChat,
						SelectedModelID: "m-0",
						Compact:         compact,
						OnAddProvider:   func() { addClicked = true },
					})
				})
			}
			tt := ui.NewTester(view, w, h)
			tt.Frame()
			trigger, ok := tt.Find("Model 0")
			if !ok {
				t.Fatal("missing trigger")
			}
			clickRect(tt, trigger)
			tt.Advance(400 * time.Millisecond)
			tt.Frame()

			addBtn, ok := tt.AccessByRole(ui.RoleButton, "Add provider")
			if !ok {
				t.Fatal("Add provider button missing with 10 providers")
			}
			if addBtn.Bounds.Y+addBtn.Bounds.H > float32(h) || addBtn.Bounds.H <= 0 {
				t.Fatalf("Add provider button clipped out of viewport (%dx%d): %+v", w, h, addBtn.Bounds)
			}
			clickRect(tt, addBtn.Bounds)
			if !addClicked {
				t.Fatal("Add provider button click did not fire")
			}
		})
	}
}
