---
name: mygo-components
description: Pick MyGo's own widget before composing layout by hand. Use when writing or changing native UI that imports github.com/egoist/mygo/ui — a new screen, table, form, navigation, feedback, status, empty state or split pane, a screen for phones or tablets, a styling/theme pass, or any moment a screen "seems to need a widget MyGo lacks". Reconciles each UI need against the official MyGo inventory at the version go.mod compiles against, and records the verdict.
license: MIT
metadata:
  mygo: "0.10.0"
---

# Reconcile against MyGo's inventory

A UI need is answered by the widget that already carries its meaning.
`Row`, `Column` and `Text` compose what no widget covers; choosing them is a
recorded decision, not the default — the decision being *structure*, never a
widget's job rebuilt by hand.

A screen is three tiers, by how much of it each should carry:

- **Structure** — the layout family: `Row`/`Column`, `Grid`, `Split`,
  `Scroll`, `Spacer`, `Divider`, sized by the theme (`t.Space`, `t.Rem`).
  Most of the screen; heavy use here is the point.
- **Semantics** — the map: one widget per need, at the point of need.
  Their count follows the needs; a widget composed to imitate another is the
  tell its row retires.
- **Overlays** — `Popover`, `Modal`, `AlertDialog`, toasts, `WebView` — are
  spent on a trigger: a right-click, a rare irreversible question, a transient
  outcome, a task that must finish first. Piling up is a structure problem;
  the fix is `Split`, `Tabs`, `Sidebar`, not more chrome.

Scope: widget choice, layout skeletons, visual consistency, accessibility that
comes from using the real widget; product design is the project's, and a
third-party design system is `../mygo-community`. Making a
change move is `../mygo-motion`; painting beyond widgets is `../mygo-drawing`.

The whole skill is one move: **reconcile**. Name the need, put it against the
official inventory, and record which side wins.

## Where the rest is

| Material | Reached for |
|---|---|
| `references/sections.md` | the catalogue's 13 sections, in its order: one row per need — the widget, the tell it retires, and its page |
| `references/guides.md` | once the widget is chosen: how it should look, move and be announced — theme, text, transforms, drag, routing, direction, language, roles, the inspector |
| `$MYGO/docs/ui/README.md`, where `MYGO=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)` | the catalogue itself, as the newest release documents it |

On phones (iOS and Android) the same inventory runs; the idioms the
desktop lacks — the `ui/mobile` kit, the system's tabs and pushed stacks,
fingers and the wheels — are catalogued by `../mygo-mobile`. Reconcile a
phone screen here first: the kit's widgets retire the same tells.

## Reconcile, before the first line of layout

1. **Resolve the source, newest first.** Version protocol at `../mygo-usage` §
   *What this version has*: the copy `go list -m -f '{{.Dir}}'` names is what
   compiles and may **lag** the site; a widget the site has and the module
   lacks is an upgrade, not a wrapper — upgrade the module, then re-read these
   tables. Read the module's copy for what compiles — the catalogue is
   `$MYGO/docs/ui/README.md`, the constructors are
   `grep -rhE '^func [A-Z][A-Za-z0-9_]*[\[(]' --include='*.go' --exclude='*_test.go' $MYGO/ui | sed -E 's/func ([A-Za-z0-9_]+)[\[(].*/\1/' | sort -u`
   (every package-level constructor: generics and hand-written ones, tests left
   out). Read the docs' prose, not only the signature: the same page states the
   keyboard, focus and assistive-technology behaviour you would otherwise
   rebuild.
   Done when: every widget you plan to use was opened in the copy that has it,
   and you know from `go list -m -versions` whether a newer release is ahead of
   this app.

2. **Name the need, not the shape.** "Report that the save worked" and "two
   panes the user can resize" are needs; "a row with two texts" is a shape.
   Restate shapes as needs, then find the row in `references/sections.md`.
   Done when: every UI need in the change has a row, or a recorded gap.

3. **Read the widget's whole capability set** before building around it — its
   page is the one the row's Page column names, `$MYGO/docs/ui/<page>.md`, and
   it states what a signature cannot: keyboard, focus, selection, the
   assistive-technology roles. `go doc github.com/egoist/mygo/ui.TableColumn`
   and `sed -n '/type ListState struct/,/^}/p' $MYGO/ui/list.go` answer for a
   method or field the page leaves implicit. The usual failure is using a
   widget for its pixels and then hand-building what it already does —
   sorting, resizing, reordering, in-place rename, menus, keyboard, focus,
   disabled reasons, screen-reader roles.
   Done when: for every stateful widget in the change, each behaviour you plan
   to hand-build has been checked against its methods and fields.

4. **Extend only on a real gap.** No widget carrying that meaning, after step 3,
   means one small wrapper in the project's widget package — never inline in a
   page, never a second copy elsewhere (`$MYGO/docs/ui/custom-widgets.md` covers
   the lookless base widgets a wrapper composes: `Box`, the `*Base` variants,
   and the parts they return). Its doc comment names the widgets you checked,
   why each is a different meaning, and the MyGo version checked. A stale "MyGo
   has no X" comment is a bug: re-check it against the source go.mod resolves
   to whenever you touch the file.
   Done when: the wrapper names the widgets it replaces, and no comment in the
   change claims a gap that the module already fills.

5. **Verify** (commands at the end). Done when the audit output is fixed or
   explained, and every touched interaction has a `ui.NewTester` test.

## Lay it out without literal geometry

- Size with the theme: `t.Space(n)`, `t.Rem(n)`, `t.FontSize`, `t.Radius`. A
  literal width is a column that must stay fixed; name it and say why.
- Give a container a face: `Background(t.Surface).Radius(t.Radius).Border(1, t.Border)`.
  A table on the window background reads as unfinished, not minimal.
- A pane the user will want bigger is `Split`, not a fixed size.
- Separate sections with `ui.Divider`, and hold space open with `ui.Spacer`; a fixed-height empty `Box` is the hand-rolled copy.
- Empty state: centred icon, one sentence, and the action that fills it. A
  muted "no data" line over `Grow(1)` reads as a bug.
- Density is a theme decision (`Spacing` 3/4/5), not a per-widget padding.

## Feedback lands where the action is

- The outcome appears beside the control: `c.Toast` for transient, a persistent
  notice block while the condition holds, `AlertDialog` only for a question.
- A log is a record, not a report. Logging and showing nothing on screen is the
  "I clicked it and nothing happened" bug report.
- Success is a message too: silent success and silent failure look the same.

## Verify

Build and test as `../mygo-usage` § *Verifying a change* says, with a
`ui.NewTester` test for the interactions you touched. This skill adds its own
checks.

Drift: every entry under Actions → Images in `"$MYGO"/docs/ui/README.md` has a
row in `references/sections.md` or a recorded gap, and every page the Page
columns name exists under `"$MYGO"/docs/ui/`. Then ask what the newest release
has, since the map follows the site and the app may lag it:

```bash
names() { grep -rhE '^func [A-Z][A-Za-z0-9_]*[\[(]' --include='*.go' --exclude='*_test.go' "$1/ui" | sed -E 's/func ([A-Za-z0-9_]+)[\[(].*/\1/' | sort -u; }
V=$(go list -m -versions github.com/egoist/mygo | tr ' ' '\n' | tail -1)
go mod download github.com/egoist/mygo@$V && NEW=$(go env GOMODCACHE)/github.com/egoist/mygo@$V
diff <(ls "$MYGO"/docs/ui) <(ls "$NEW"/docs/ui)   # catalogue pages added since
diff <(names "$MYGO") <(names "$NEW")              # constructors added since
```

A name there that the module go.mod requires lacks is an upgrade, not a
wrapper — step 1 says how. The tester's full surface is
`"$MYGO"/docs/ui/testing.md`, wider than the calls a change usually needs:
`tt.SetLocale`, `tt.SetRegion`, `tt.SetDirection`, `tt.SetDark`, `tt.Advance`
for anything timed.

Audit, pointed at the view packages (`UI_DIR`):

```bash
UI=${UI_DIR:-./internal/ui}
# Literal geometry: each hit is either a real fixed column or an unmigrated default.
grep -rnE '\.(Width|Height|FontSize|Padding|Gap)\([0-9]' "$UI" --include='*.go'
# Capabilities you may be rebuilding by hand.
grep -rnE 'Sortable:|Columns:|CellMenu|HeaderMenu|Reorder:|EditableText|FollowEnd' "$UI" --include='*.go'
# Feedback: toasts present, and how many outcomes only reach a log.
grep -rn 'Toast' "$UI" --include='*.go'
# Overlays: each hit names the trigger that opens it; a pile of them is a structure problem.
grep -rnE 'Popover|Modal|AlertDialog|WebView' "$UI" --include='*.go'
```

Done when: the inventory grep ran against the module version go.mod resolves to;
every UI need has an official widget or a recorded gap; the page for each widget
you chose was read; each audit hit is fixed or explained in the change
description; touched interactions have a tester test.
