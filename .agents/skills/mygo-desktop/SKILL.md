---
name: mygo-desktop
description: "Desktop services of a MyGo app that reach outside the window — dialogs, notifications, clipboard, shell, displays, theme and accent, power, network status and proxies, secrets, watching files, global shortcuts, menus and tray icons, sound and the media session, the system's permissions (Accessibility, the microphone), released updates, document-based apps, launcher apps, and app lifecycle beyond Run. Use when the app must reach the operating system — ask the user for a file or an answer, notify, store a token, follow dark mode, register a shortcut or menu, put an icon in the tray, ask for Accessibility or the microphone, react to a second instance or an opened file, or the app is document-based or a launcher. It also covers shipping: building, signing, notarizing, packaging an installer and publishing a release."
license: MIT
metadata:
  mygo: "0.10.0"
---

# Desktop services

A MyGo app reaches the operating system through package-level services, each
safe from any goroutine: `mygo.Dialog`, `Notification`, `Clipboard`, `Shell`,
`Screen`, `Theme`, `Power`, `NowPlaying`, `Network`, `Secrets`, `WatchFiles`,
`GlobalShortcut`, and the app's menus, tray icon and lifecycle hooks. This
skill routes a need to its service and carries the rules that bite; the API
surface stays in the module docs, and the version protocol below is what
keeps this file true across MyGo releases.

Scope: services outside the window, and the build that ships it; widgets
inside it are `../mygo-components`.

## Where the rest is

| Material | Reached for |
|---|---|
| `$MYGO/docs/native.md`, where `MYGO=$(go list -m -f '{{.Dir}}' github.com/egoist/mygo)` | every service above: options, returns, per-platform notes |
| `$MYGO/docs/native-modules.md` | a Go interface implemented in Swift, Rust or Zig — platform code Go lacks; experimental, may break in any release |
| `$MYGO/docs/menus.md` | menu templates, roles, accelerators, context menus, tray icons |
| `$MYGO/docs/app.md` | lifecycle hooks, quitting, single instance, deep links, file associations, recent documents, login, directories, Dock and taskbar |
| `$MYGO/docs/documents.md` | document-based apps: `NewDocuments`, autosave, recovery copies, the File menu, files changed by other apps |
| `$MYGO/docs/launchers.md` | launcher apps in the manner of Spotlight or Raycast: the panel, the shortcut, finding and launching installed apps |
| `$MYGO/docs/data-transfer.md` | clipboard and drag payloads beyond text and images |
| `$MYGO/docs/audio.md` | the `audio` package: sounds, streams, players, codec imports |
| `$MYGO/docs/updates.md`, `$MYGO/docs/github-actions.md` | update signing keys, release sources, publishing from CI |

## Resolve the version, then read the section

Protocol at `../mygo-usage` § *What this version has*: read the section of
each service you are about to call in the copy `go list -m -f '{{.Dir}}'`
names, prose included — the per-platform notes state behaviour you would
otherwise guess at. Done when every option you pass exists in that copy.

## Need → service, and the rule that bites

| Need | Service | The rule that bites |
|---|---|---|
| Ask for a file, a save path or an answer | `mygo.Dialog.Open/Save/Message` | Blocks until answered: call it from a bound method or a goroutine of the app's own; `Parent` attaches it to a window (a sheet on macOS). Cancel arrives as `nil`, `""`, or the button index; `CancelButton` defaults to the first button labeled Cancel or No — set it by index when Escape must keep the data. `FileFilter` takes `MIMETypes` (`image/*`) beside extensions |
| Tell about a finished job | `mygo.NewNotification` | An outcome beside the control, in the window, is `c.Toast` (`../mygo-components`); this is for a job that may finish while the user is elsewhere. macOS shows them for packaged apps only (`NotificationsSupported()`); the first `Show` waits for the permission answer (`ErrNotificationsDenied`); a clicked one stays in Notification Center until `Close`, or `ClearNotifications` on `OnDidBecomeActive`; `ID` routes a click that relaunches the app; `NotificationOptions.Image` shows a picture, a track's cover |
| Clipboard, plain | `mygo.Clipboard.WriteText/ReadText/WriteImage` | Files, custom formats and lazy providers go through `transfer.Data` (`data-transfer.md`); a page may also use `navigator.clipboard`; a secret goes up with `ClipboardOptions{Concealed: true}` so clipboard managers leave it out of their histories; `Clipboard.OnChanged` tells when the system clipboard changes (main thread) |
| Open, reveal, trash, preview | `mygo.Shell.OpenExternal/OpenPath/ShowItemInFolder/TrashItem`, `PreviewItem` (Quick Look, macOS) | `TrashItem` fails where the trash cannot take the item, and leaves it in place; on macOS it returns the resulting path (`TrashItemResult`), and when Windows deletes for good all the same, it fails and says so; `FileIcon`'s size is DIPs × the display's scale factor; `TypeIcon` gives a file type's icon with no file on disk |
| The installed apps, as a launcher shows; the app a URL opens with | `mygo.Shell.InstalledApps/LaunchApp`, `Shell.DefaultApp` | Reading them touches the disk, so keep it off the main thread; draw only the icons that show, on the main thread, and keep them |
| A launcher in the manner of Spotlight or Raycast | the assembly `$MYGO/docs/launchers.md` walks through: a `Panel` window created `Hidden` and hidden — never closed (`OnBlur` hides it, Escape's `OnClose` is prevented and turns into a hide), a `GlobalShortcut`, `ActivationPolicyAccessory`, or `LSUIElement` in the packaged config | The panel takes the keyboard without activating the app (macOS) — the app the user was in keeps its menu bar and gets it back on hide; pick a shortcut the big launchers leave free: Raycast and PowerToys Run take Alt+Space; the apps and their icons cost what the row above says |
| Which display; rearrange on change | `mygo.Screen` | `WorkArea` excludes menu bar, Dock and taskbars; `DisplayMatching(rect)` names the display a window is on; `OnDisplaysChanged` re-places windows |
| Follow dark mode, accent, contrast | `mygo.Theme` | `SetSource` before `Run` starts the app in a saved appearance; `Preferences()` is read once and kept until `OnUpdated`; the default `ui` theme already follows accent, contrast and text scale |
| A long task keeps the machine awake; a server keeps running while backgrounded | `mygo.Power.KeepAwake(reason, displayOn)`; backgrounded with no App Nap, machine may sleep: `Power.KeepRunning(reason)` | Returns a release function — defer it; `OnSuspend`/`OnResume` pause and resume the work around it |
| A sound effect or music | the `audio` package (`DecodeSound`, `OpenStream`) | Codecs are imports (`audio/vorbis`, …); an `OpenStream` player closes its file — close it when done; a `Sound`'s players need no closing; `Player.SetPreservesPitch` keeps a voice's pitch at 1.5×/2×; mixed in Go, no cgo, browsers included |
| Show what plays; take media keys | `mygo.NowPlaying.Set` + `OnCommand` | While it shows something, media keys drive the app: declare exactly the `Commands` bits you handle, mirror playback back with `SetPlayback`, and `Clear()` when playback stops; a track with several artists names them all in `Artists` (MPRIS lists each, the rest join with ", "), and on Linux an MPRIS client may `Raise` the player — the window that had the keyboard last shows |
| Online, metered | `mygo.Network` | `Online` is a route out, not a server that answers; the `OnChanged` listener runs on the main thread; push the status to views as a broadcast typed event |
| Go HTTP follows the system proxy | `netproxy.Transport()` | Environment variables win over system settings; system answers are kept 5 s; MyGo's own requests (updater, fetch and websocket plugins) already use it |
| A token or key in the system store | `mygo.Secrets` | At most `MaxSecretSize` (2560 B); `errors.Is(err, errors.ErrUnsupported)` is a machine without a credential store — fall back to asking each run; a `mygo dev` build keeps secrets under `<identifier>.dev`, apart from the installed app's |
| React to file changes | `mygo.WatchFiles` | Own goroutine draining `Next`; each batch is the diff since the last — the hint to re-read, not a changelog; 50 ms debounce, 500 ms `MaxDelay`; a gone directory is a `FileRemove` of `.` then `io.EOF`; `ErrWatchLimit` at `MaxEntries`; `HintsOnly` trades paths for cost — for a reloader only |
| Works while backgrounded | `mygo.GlobalShortcut.Register`; telling the desktop what it does, `RegisterWith` | The callback runs on the main thread, briefly; a taken key fails to register; under Wayland — an app on XWayland included — the desktop portal provides it (GNOME 48+, KDE 6), shows the shortcuts in its settings, and the user may rebind or decline one; `RegisterWith` hands back the keys the desktop gave |
| The system's permissions: Accessibility, Screen Recording, the microphone, the camera | `plugins/permissionflow`: `Check`, `Request`, `Guide` | Where the user must drag the app into a list, `Guide` opens System Settings at the page and shows the panel to drag it by; all Go — no JavaScript package, nothing to `mygo.Use`; a `mygo dev` build is signed with your Apple Development identity, so a granted permission survives rebuilds |
| Menus, tray icon | `mygo.NewMenu`, `mygo.NewTray` | Templates of `*mygo.MenuItem`; roles carry standard labels, keys and platform pruning — keep `RoleAppMenu`/`RoleEditMenu` on macOS; change items in use through their `Set*` methods so the native menu follows; `NewMenuIconSVG` makes a menu icon of the `ui.SVG` the app already draws with `ui.Icon`; `NewTray` errors without the AppIndicator library on Linux — name the icon (`TrayOptions.ID`) so a desktop shell restart re-finds it |
| One instance at a time | `mygo.App.RequestSingleInstanceLock` | `false` in the second instance — return from `main`; its argv reaches `OnSecondInstance`; on Windows and Linux this is also the road later launches' deep links and files take; the lock holds until the process exits, so work after `Run` returns never overlaps a new instance — a launch meanwhile queues for it |
| Opened by URL or by file type | `App.OnOpenURL` / `App.OnOpenFile` | Register before `Run` to catch the launch arguments too; schemes and file types are declared in the mygo config; `RegisterURLScheme` covers unpackaged apps |
| A document-based app — a window per file, autosave, crash recovery | `mygo.NewDocuments(DocumentsOptions[T]{…})` before `App.Run` | Autosave-in-place (5 s after the last edit, the default) never asks; `AutosaveOff` and the can't-save-in-place cases ask on close; every unsaved change keeps a recovery copy under `Recovery/` in `PathUserData` — a crash or forced quit loses nothing, the documents come back edited; `Set` with `Equal` un-edits when undo returns to the file's content; a content the app mutates in place needs `Snapshot` + `Changed()`; a file another app changed is re-read (`OnReload`) or conflicts (`Save Anyway`); declare `fileAssociations` in the config, and opened files ride the single-instance lock on Windows and Linux |
| Data and logs in the right place | `mygo.App.Path(PathUserData/PathCache/PathLogs/…)` | Directories derive from the app name and are created on first use; `SetPath` isolates test data |
| Start with the system | `App.SetOpenAtLogin` | Needs the packaged app on macOS 13+; `WasOpenedAtLogin` starts that session hidden |
| Install a released update | `mygo.Updater` | Only updates signed with the `mygo keygen` pair are accepted, and losing the secret key strands installed apps; the public key and the release source — a GitHub repo (give it `tagPrefix` when it shares releases) or an HTTPS `url`, bare, no query or fragment — live in the mygo config; stalled and transient downloads retry, deltas where the source serves them; `OnInstalled(fn)` runs on the main thread once an update is installed; the `plugins/updater` update window on top of it — checks, preferences, `native.Plugin` — is a row of `../mygo-plugins` |

## Lifecycle beyond `Run`

- `Run` belongs to the main goroutine; windows are created in `WhenReady`.
  Before it, `main` sets the app up: bind, listeners, `SetName`, `SetMenu`,
  `Theme.SetSource`, `SetOpenAtLogin`, `RegisterURLScheme`, and reads of
  `App.Path`, `App.Locale` (`App.ChosenLocale()` reports the language the
  app chose, `""` follows the system), `Power.IsOnBattery`. Everything
  else panics with
  a message naming the call: call it from `WhenReady` on.
- Closing the last window quits, unless `OnWindowAllClosed` has a listener —
  the macOS pattern keeps the app running and reopens on `OnActivate`.
  `Quit` walks `OnClose`, `OnBeforeQuit`, `OnWillQuit`; each may cancel.
  `Exit(code)` skips the events; `Relaunch(args...)` restarts and passes
  the arguments to the new instance.
- The OS ending the session (logout, restart, shutdown; Windows and macOS)
  runs those same listeners with `e.SessionEnding` set: the quit cannot be
  canceled, and the process may end as soon as they return — state saving
  there is synchronous, no dialogs, no goroutines to wait for. Linux hears
  no session end: shutdown arrives as `SIGTERM`, which quits cancelably.

## Ship it

`go tool mygo build` in a native-UI app (`bun run build` with a web
frontend) compiles for production and packages into `build/<os>-<arch>/`.
`-platform` takes `GOOS/GOARCH` targets, `darwin/universal` combining both
Macs; MyGo needs no cgo, so any machine builds every target:

```sh
go tool mygo build -platform darwin/universal,windows/amd64,linux/amd64
```

What lands: an app bundle and a disk image on macOS, an executable and an
NSIS installer on Windows, and on Linux an executable, a desktop entry, an
archive with its install script, `.deb`, `.rpm` and a PKGBUILD. Name,
identifier, icon, version and extra resources are the mygo config's,
`resources` included.

The trap: a macOS app is **ad hoc signed** by default and Gatekeeper blocks
it everywhere but the machine that built it. Shipping means a Developer ID
and notarization (`macos.signingIdentity`, `macos.notarize`). `-upload`
puts the artifacts on a GitHub release (created as a draft) or an S3
bucket, update archives with them when `updates` is configured; build each
platform in CI, where macOS runners sign and notarize and the secrets are
`MYGO_WINDOWS_CERTIFICATE_PASSWORD`, `MYGO_UPDATER_PRIVATE_KEY` and the
notary keychain.

Details: `$MYGO/docs/distribution.md`, and `$MYGO/docs/github-actions.md`
for the workflow. Done when: `mygo build` succeeded for every platform the
app ships, and anything that would reach users unsigned or unnotarized is
fixed or named in the handoff.

## Verify

Build and test as `../mygo-usage` § *Verifying a change* says. The tester
covers this skill's surface where it reaches the window: `tt.Clipboard`,
`tt.Announcements`, `tt.OpenedURLs`, `tt.Menu`/`tt.ChooseMenuItem`,
`tt.SetDark`, `tt.SetPreferences`, `tt.SetLocale`, `tt.SetDirection`. It
cannot answer a native dialog, deliver a real notification, touch the
system keyring or the desktop's proxy settings: drive those by hand on the
real platform.

Done when: every service option you passed exists in the copy go.mod
resolves to, and each of those tester-blind paths is named in the handoff
as unverified, left for a human to drive on the real platform.
