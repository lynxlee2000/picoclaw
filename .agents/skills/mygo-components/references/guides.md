# What any widget needs, once it is chosen

The catalogue sections answer *which widget*; these answer *how it should
look, move and be announced*. Their page is a guide rather than a widget:
`$MYGO/docs/ui/<page>.md`.

## Theme and text

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Theme, accent, density, text scale | `c.SetTheme(&t)` with `Spacing`, `FontSize`, `Radius`, `Accent`; size your own elements with `t.Space(n)`, `t.Rem(n)` | a literal `FontSize(13)` per element, a dark-mode branch of your own | `styling` |
| The desktop's settings | `c.Preferences()`: accent, high contrast, text scale — the default theme already follows them | a settings screen for values the system already reports | `styling` |
| One text whose spans differ in style | `ui.RichText(c, spans…)` | a `Row` of styled `Text` fragments | `text` |
| One line too long, keeping its end | `Element.TruncateStart()` beside `SingleLine`/`MaxLines` (the ellipsis moves to the start) | a measured substring by hand | `text` |
| Text over art, a heading wrapped evenly | `Element.TextShadow(…)`/`TextStroke`; `Balance`, `Pretty` | a blurred copy of the text behind it, line breaks by hand | `text` |

## Motion and transforms

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Motion, enter/exit | `Element.Transition(ui.ElementTransition{Enter: &ui.Motion{…}})`, keyframes, `Element.Spring`; reduced motion is honoured by the widgets | a fade built from a bool and a timer | `transitions` |
| A visual move, scale or rotation; depth | `Element.Translate`, `Rotate`, `Scale`, `Skew`, `TransformOrigin`; toward the viewer: `TranslateZ`, `Translation3D` | an absolutely positioned copy that ignores the pointer | `transforms` |
| Several stages on one playhead | `Element.Timeline(key, ui.TimelineOptions)`; a single value `Element.AnimateTo`/`AnimateWith` | percentages recomputed each frame | `motion` |

## Interaction

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A value dragged within the window, or files dropped on a target | `Element.Draggable`, `ui.DragOver[T]`/`ui.Drop[T]`, `ui.DataDragOver`/`ui.DropData`, `Element.DroppedFiles` | pointer tracking on `InputEvent` plus a bool | `drag-and-drop` |
| Pages with history | `ui.Router` + sidebar or tab paths | an `int` section field, no back | `navigation` |

## Window, direction and language

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| The window's options, or a title bar the view draws | `mygo.WindowOptions` (`StateKey`, min size, `TitleBarStyle`, `IgnoreMouseEvents` for click-through from creation), `c.TitleBar()`; a card inset from the window's edges sizes its radius concentric with them: `win.CornerRadius() - inset` | fixed window chrome drawn inside the page | `windows` |
| A layout from the right | `Element.Direction`, `MarginStart`/`MarginEnd`, `PaddingStart`/`PaddingEnd` and the other logical edges | mirrored `Left`/`Right` arithmetic | `right-to-left` |
| The window's language and regional formats | `c.Locale`, `c.Region`, `Element.Lang`; the widgets' own strings follow them; compact numbers, currency, "3 minutes ago": `i18n.NumberOptions`, `FormatRelativeTime` | hardcoded labels and `1/2/2006` | `$MYGO/docs/i18n.md` |

## Assistive technology and the inspector

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Names and roles | `.Label()`, `.Role()`, `.Description()`; announce async results with `c.Announce` | a screen reader given nothing to say | `accessibility` |
| See why a box is off by 4px, or tune it live | the window's developer tools (`F12`): styles edit live, **Copy** hands over the element, its styles and its values, **Copy as Go** writes the calls; `$MYGO/docs/ui/inspector.md` | the 4px guessed from the source | `inspector` |

## Pixels beyond widgets

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Clip or mask an element | `ClipInset`, `Painter.ClipPath`, `MaskLinearGradient` and the radial and conic kin, `Masks` to layer them | stacked faded copies | `drawing` |
| Pixels painted of your own | `ui.NewCanvas`; painters and shaped text in `$MYGO/docs/ui/drawing.md` | a stack of `Box`es imitating a control's face | `drawing` |
