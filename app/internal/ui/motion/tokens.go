package motion

import (
	"time"

	"github.com/egoist/mygo/ui"
)

// Shared timing table for PicoBot's native UI motion.
// Keep durations and springs named here rather than scattering inline literals.
const (
	RevealEnterDuration = 420 * time.Millisecond
	RevealExitDuration  = 360 * time.Millisecond
	ThemeRevealDuration = 460 * time.Millisecond
	OverlayEnterTime    = 170 * time.Millisecond
	OverlayExitTime     = 120 * time.Millisecond
	ControlColorTime    = 140 * time.Millisecond
)

var (
	// RevealEase smoothly accelerates out of the trigger button and glides across the window.
	RevealEase = ui.CubicBezier(0.4, 0, 0.2, 1)

	// ControlEase animates subtle button/border color and shadow transitions.
	ControlEase = ui.Animation{Duration: ControlColorTime, Ease: ui.EaseOut}

	// OklabColorEase interpolates saturated theme or status colors without muddy gray midpoints.
	OklabColorEase = ui.Animation{Duration: 220 * time.Millisecond, Ease: ui.EaseOut, Oklab: true}

	// PopoverTransition animates anchored popovers with direction-aware Flip motion.
	PopoverTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: OverlayExitTime,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 6, Scale: 0.96, Flip: true},
		Exit:         &ui.Motion{Y: 4, Scale: 0.97, Flip: true},
	}

	// PickerTransition springs autocomplete pickers into place while keeping
	// immediate legibility on the opening keystroke.
	PickerTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: OverlayExitTime,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 8, Scale: 0.98, Opacity: 1},
		Exit:         &ui.Motion{Y: 4, Scale: 0.98},
	}

	// DialogPanelTransition animates custom DialogBase preview windows.
	DialogPanelTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: OverlayExitTime,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 10, Scale: 0.95, Opacity: 1},
		Exit:         &ui.Motion{Y: 6, Scale: 0.96},
	}

	// BackdropFade softly fades modal scrims, including under ReduceMotion.
	BackdropFade = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Animation{Duration: OverlayEnterTime, Ease: ui.EaseOut, NonMotion: true},
		ExitDuration: OverlayExitTime,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{},
		Exit:         &ui.Motion{},
	}

	// CollapseSlotTransition smoothly glides inline panels and banners in/out
	// while keeping controls immediately hit-testable on the opening frame.
	CollapseSlotTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Y: 8, Opacity: 1},
		Exit:         &ui.Motion{Y: 6},
	}

	// TileTransition animates attachment tiles popping in and collapsing out.
	TileTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: 140 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Scale: 0.9, Opacity: 1},
		Exit:         &ui.Motion{Scale: 0.85, Collapse: true},
	}

	// BadgePopTransition pops small selection badges in and out without chasing layout resizes.
	BadgePopTransition = ui.ElementTransition{
		Colors:       true,
		Animation:    &ui.Snappy,
		ExitDuration: 100 * time.Millisecond,
		ExitEase:     ui.EaseIn,
		Enter:        &ui.Motion{Scale: 0.5},
		Exit:         &ui.Motion{Scale: 0.5},
	}

	// StageSpring slides the desktop right Stage pane open and closed without bounce.
	StageSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 240 * time.Millisecond}}

	// DockIndicatorSpring glides the active pill between mobile dock destinations.
	DockIndicatorSpring = ui.Animation{Spring: ui.SpringOptions{Duration: 260 * time.Millisecond, Bounce: 0.12}}

	// IconSwapTransition cross-scales icons (e.g. copy -> check, send -> stop).
	IconSwapTransition = ui.ContentTransition{Animation: &ui.Animation{Duration: 150 * time.Millisecond, Ease: ui.EaseOut}}

	// NumericTransition rolls digits smoothly for live counters and percentages.
	NumericTransition = ui.ContentTransition{Numeric: true, Animation: &ui.Animation{Duration: 180 * time.Millisecond, Ease: ui.EaseOut}}
)
