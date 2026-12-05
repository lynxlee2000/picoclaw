# The catalogue, section by section

One section per section of `$MYGO/docs/ui/README.md`, in its order: find
the need, take the widget, recognise the tell. The fourth column is the
widget's page, `$MYGO/docs/ui/<page>.md` — read it before building around
the widget; it carries the keyboard, focus, selection and screen-reader
behaviour a signature cannot.

## Actions

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A row of controls along a window | `ui.Toolbar` | `Row` of `Button`s: loses one tab stop, arrow keys, overflow menu | `toolbar` |
| A command with options | `ui.MenuButton`; a menu of choices with their current one ticked `ui.PopoverMenuButton` — `PopoverMenuButtonOptions` places the menu (`At`/`Self`), styles its rows (`Item`), and `Open` opens it from code; plain `ui.PopoverMenu` takes the same `Panel`/`Item` options | `Button` + `Popover` wired by hand | `menu-button` |
| A main action joined to related ones | `ui.SplitButton` — one control, `.Button` acts and `.Arrow.Menu` opens the related actions; in accent: `ui.PrimarySplitButton` | a `Button` beside a `MenuButton` as two controls | `split-button` |
| A menu item that deletes, explains or carries a value | `MenuItem.Danger`, `.Subtitle`, `.Trailing`, `.Content` (anything at all, a download row with a progress bar); a count at the trailing edge `Badge`, in the column the menu's badges share (`BadgeAlign`); `Menu.MaxWidth` caps width; `Icon`/`IconColor` in drawn menus | a hand-drawn menu row; a destructive item the theme reads as safe | `context-menu` |
| Every menu of a window drawn in the window — the table's, the editor's, text inputs' too | `c.SetMenuPresentation(ui.PopoverMenus)` | per-widget menu styling | `context-menu` |
| Right-click on an element, row, cell or header | `Element.ContextMenu`, `ListState.CellMenu`, `ListState.HeaderMenu` | `Popover` placed at the pointer | `context-menu` |
| A button that stays pressed | `ui.Toggle`, `ui.ToggleGroup` | `int` field plus accent tint | `toggle` |
| One of a few adjacent views | `ui.Segmented` | Row of buttons with an index | `segmented` |
| Push button, main action | `ui.Button`, `ui.PrimaryButton` | `Box` + `OnClick` | `button` |
| Icon-only button | `ui.Button(c, "").Children(Icon).Label(...).Tooltip(...)` | clickable icon with no name | `button` |
| A URL or a router page | `ui.Link` | `Text` + `OnClick` | `link` |

## Choices

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| On/off setting | `ui.Switch` | checkbox labelled like a setting | `switch` |
| Checks, one or a group | `ui.Checkbox`, `ui.CheckboxGroup` | `Box` + tick glyph | `checkbox` |
| One of a few, all visible | `ui.RadioGroup` | buttons with a selected style | `radio` |
| One of many | `ui.Select`; long and typable `ui.Combobox`; free text with hints `ui.Autocomplete` | `TextInput` + validation later | `select`, `combobox`, `autocomplete` |
| Value in a range, or two | `ui.Slider`, `ui.RangeSlider`, `ui.StepSlider` | number box the user must compute | `slider`, `range-slider` |
| Value stepped by arrows | `ui.Stepper`; typed as well `ui.NumberInput` | `TextInput` + parse on submit | `stepper`, `number-input` |
| Stars, a level out of a few | `ui.Rating` | `Row` of star glyphs and an `int` | `rating` |

## Text input

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A decimal number typed in, by a person | `ui.DecimalInput` | a `TextInput` and a parse on submit, floats and all | `decimal-input` |
| One line, many lines | `ui.TextInput`, `ui.TextArea` | — | `text-input` |
| Search with Escape to clear | `ui.SearchField` | `TextInput` + a clear button | `search-field` |
| Rename in place | `ui.EditableText` | a dialog to change a name | `editable-text` |
| Tags, recipients | `ui.TokenField` (`Query` reads the text being typed) | comma-split string | `token-field` |
| Find inside a document | `ui.FindBar` | ad-hoc search field plus counts | `find-bar` |
| Attributed text with formats, links, headings, lists, images | `richtext.NewDocument`, `richtext.ParseMarkdown`/`ParseHTML`/`ParseRTF`, `richtext.Editor` | `TextArea` behind a row of format toggles | `rich-text-editor` |
| Text the app owns: native composition, retained geometry | `ui.TextInputBuffer`, `ui.TextAreaBuffer`, `ui.TextInputClient` | a `Box` wired to `HandleTextInput` by hand | `text-input-client` |

## Code

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Code or JSON, read-only | `github.com/egoist/mygo/ui/editor` | `TextArea` with monospace | `code-editor` |
| Code with carets, folding, completions, diagnostics, snippets | `editor.View` + `editor.Buffer`; templates with fields and Tab stops: `editor.ParseSnippet`, `State.InsertSnippet` | `TextArea` plus a gutter built by hand | `code-editor` |
| The changes between two texts | `editor.DiffView` + `editor.DiffState` (`DiffSplit`/`DiffUnified`); the split's divider drags, `SplitPercent` holds its share | two text areas and a column of markers | `diff-viewer` |

## Documents

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Markdown, read-only | `ui/markdown.View` | pre-split paragraphs of `Text` | `markdown` |

## Dates and colors

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A day of a month | `ui.Calendar` | a `GridView` of numbers and a `time.Time` | `calendar` |
| A date, or a time of day, in a field | `ui.DateInput`, `ui.TimeInput` | three `TextInput`s and a parse | `date-input`, `time-input` |
| A colour, as a swatch or a picker | `ui.ColorWell`, `ui.ColorPicker` | a hex `TextInput` and a preview `Box` | `color-picker` |

## Collections

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A data table, a spreadsheet | `ui.Table` + `Sortable`, `Fixed`, `RowHeader`, `CellSelect`, `Columns`, `CellMenu`, `Reorder`, `EditableText`, `Key`, uniform `RowHeight`; a spreadsheet's chosen cell and stripes: `ListState.HeaderCell`, `CellsStyle` | header `Row` with literal widths, rows built in a loop | `table` |
| Rows of any height, appending; a chat or log | `ui.List` + `Key`, `FollowEnd`, `Header`, `Reorder`, `DragSelect`; rows gliding as neighbours come, go or move: `MoveAnimation` (with a `Key`); a fold opening in the last row: `HoldPlace` keeps the clicked line put; `DragRows` drags rows to targets elsewhere; the app picks the row: `Choose(row)`, a `Key` keeping the choice with its item as rows shift; `EndReached` fires after layout as the user scrolls near the end, once per approach | `Scroll` + `Column` + index loops; scroll anchoring by hand | `list` |
| A tree | `ui.Tree`/`TreeItem`; large or columned `ui.Outline`, `ui.OutlineTable` | indented rows with a bool map | `tree`, `outline` |
| A grid of items | `ui.GridView` (builds what shows); layout grid `ui.Grid` | `Column` of `Row`s | `grid-view`, `grid` |

## Containers

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Two panes the user resizes | `ui.Split`, `ui.SplitVertical`, `ui.SplitPercent`, `ui.SplitVerticalPercent`; double-click resets: `SplitReset(v)` | `Width(220)`, `HeightPercent`, a bool drag flag | `split` |
| A section that opens and closes | `ui.Collapsible`; several `ui.Accordion`, `ui.AccordionItem` | bool + chevron glyph + conditional children | `collapsible`, `accordion` |
| A form | `ui.Form` + `ui.Field` + `.Description`/`.Error` + `Fieldset.Disabled` | fields stacked as `Row`s, error text tinted by hand | `form` |
| A scrolling region | `ui.Scroll`, `ui.ScrollBoth`, `ui.ScrollHorizontal`; bars per axis `ScrollbarAxes(h, v)`, their look `ScrollbarStyle` | clipping by fixed height | `scroll` |
| A carousel or pager that snaps | the scroll container's `ScrollSnap(ui.SnapMandatory)` + the item's `SnapAlign` | drag-end math and a correction animation | `scroll` |
| A heading that stays until its section passes | `Element.Sticky` | scroll offsets applied by hand | `scroll` |
| A web page inside the window | `ui.WebView` + `mygo.Window.NewWebView` | a second window that is only a browser | `web-view` |

## Navigation

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Back and forward | `ui.BackButton`, `ui.ForwardButton` | custom history buttons | `history-buttons` |
| A few pages as a row of tabs | `ui.Tabs`; parts with `ui.TabsBase` | `Row` of `Button`s and an `int` | `tabs` |
| Source list, with sections and counts | `ui.Sidebar`, `ui.SidebarItem`, `ui.SidebarSection` + `ui.Badge` | two rows of tabs, one per level | `sidebar` |
| A path back | `ui.Breadcrumbs` | breadcrumb texts with clicks | `breadcrumbs` |

## Dialogs and messages

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A question before a rare, irreversible action | `ui.AlertDialog` | acting at once; or a whole page to confirm | `alert-dialog` |
| A custom dialog | `ui.DialogBase`, `ui.Modal`, `ui.Overlay` | absolutely positioned `Box` above everything | `dialog` |
| A panel under an element | `ui.Popover` | absolutely positioned `Box` | `popover` |
| A tip on rest or focus | `.Tooltip(…)` on the element; **disabled controls show none**, so a reason lives in visible text or `Field.Description` | tooltip as the only explanation | `tooltip` |
| Transient outcome of an action | `c.Toast`, `c.ToastAction`, `c.AddToast` | the outcome only in a log line | `toast` |

## Status

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| Work done, or of unknown length | `ui.Progress`, `ui.Spinner` | nothing, or a stale "running" label | `progress`, `spinner` |
| A value inside a range, coloured by level | `ui.Meter` + `ui.MeterLevels` | a bare number | `meter` |
| A short count or label | `ui.Badge` | `Box` + `Text` + radius | `badge` |

## Charts

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| A trend, bars, an area | `ui/chart`: `Plot`, `Axes`, `NewLinear`/`NewBand`/`NewTime`, log `NewLog`/`NewSymLog` (a domain crossing zero needs `SymLog`), `Rect`/`Line`/`Area` marks | showing only the current sample | `chart` |

## Images

| Need | Use | The tell it retires | Page |
|---|---|---|---|
| An icon | `ui.Icon` over `ui.MustParseSVG`/`ui.ParseSVG` (MyGo draws icons, supplies none; the SVG may use `var()`, dark-mode media queries, text and markers); Apple's symbols on macOS: `sfsymbols.Symbol(c, name)`, which reports none elsewhere — keep an SVG fallback | text glyphs as icons | `icon` |
| A picture on the network | `netimage.Image(c, url)` — its own cache and decode off the main thread; warm it `netimage.Preload`, evict `Forget`/`Clear`, carry auth or a proxy `SetClient`; downsize at decode `netimage.DecodeBitmapScaled` | `ui.Image` + a goroutine fetching and decoding by hand | `image` |
| A picture, a person | `ui.Image`, `ui.Avatar` | a colored `Box` with the first letter | `image`, `avatar` |
| A clip that plays, or loops behind content | `ui.Video` over a `ui.VideoPlayer`: `ui/video.Open/OpenURL/OpenData` (the system's engines — sound, seek, rate) or a Go decoder, `ui.NewGIFDecoder`/`ui.NewAPNGDecoder` (silent, everywhere) | a timer replacing an `Image` each frame | `video` |
