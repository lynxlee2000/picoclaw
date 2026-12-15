# PicoClaw development

PicoClaw is a cross-platform personal assistant agent. PicoBot is its native MyGo app for desktop and mobile. Reuse the PicoClaw Gateway for agent execution and share Go application state and workflows across platforms.

## Repository layout

- The root Go module contains the CLI in [cmd/](cmd/), agent execution in [pkg/agent/](pkg/agent/), the Gateway runtime in [pkg/gateway/](pkg/gateway/), and its control API in [pkg/controlapi/](pkg/controlapi/). Keep these packages independent of MyGo.
- [app/](app/) is the PicoBot Go module. The entry point is [app/main.go](app/main.go), native views live under [app/internal/ui/](app/internal/ui/), and Gateway connection state lives under [app/internal/store/](app/internal/store/).
- Desktop can attach to or start a local Gateway, and it can connect to a remote Gateway. Mobile connects to an existing reachable Gateway. Use the existing Gateway client and device pairing flow for remote connections. [PicoBot setup](app/README.md)

## Working with MyGo

- Start with [mygo-usage](.agents/skills/mygo-usage/SKILL.md). Use [mygo-components](.agents/skills/mygo-components/SKILL.md) for native widgets and layout, [mygo-desktop](.agents/skills/mygo-desktop/SKILL.md) for desktop integration, [mygo-mobile](.agents/skills/mygo-mobile/SKILL.md) for iOS and Android, and [mygo-web](.agents/skills/mygo-web/SKILL.md) when working with embedded web views.
- Check [app/go.mod](app/go.mod) and the pinned module's docs before using a MyGo API. Reuse built-in widgets and the existing theme and [localization](app/locales/). Keep network and agent work off the UI thread and use the existing dispatch path to publish updates to views.

## Verification

- Run relevant Go tests from the module you changed. Run Gateway and agent tests from the repository root. For PicoBot, run these commands from `app/`.

  ```sh
  go test -race -tags goolm ./...
  GOFLAGS=-tags=goolm go tool mygo vet .
  CGO_ENABLED=1 GOFLAGS=-tags=goolm go tool mygo dev
  ```

- For layout or input changes, exercise the affected view with MyGo's headless tester. Check desktop layout at the minimum window size and mobile layout with touch and keyboard input where applicable. See the [PicoBot README](app/README.md) for packaging and mobile prerequisites.

<!-- CODEGRAPH_START -->
## CodeGraph

- When the repository root contains `.codegraph/`, use `codegraph_explore` before text search or direct source reads to locate code, trace calls, or inspect a change's impact. Pass the repository root as `projectPath`. When the MCP tool is unavailable, run `codegraph explore "<symbols or question>"` from the root.
- Use regular repository search in a checkout without an index. To opt in, run `codegraph init --local-only .` from the root. Use `codegraph status` to check the index and `codegraph sync` to refresh it.
<!-- CODEGRAPH_END -->

## Skill sources

These repository skills come from [transmit-bug/mygo-skills at f1232d9](https://github.com/transmit-bug/mygo-skills/tree/f1232d9d7eac162a794cc202de5305272ceaa9be). The full set is kept together so its relative links work. See the [MIT license](.agents/mygo-skills.LICENSE).
