# A2UI cards in PicoBot

From the `app` module, run the local preview with the same native renderer, theme and surface updates as chat.

```sh
go run -tags goolm ./examples/a2ui
```

Choose a time, pick a menu and try submitting the empty form. Go back to change the selection, or enter a name and four digits to finish the simulation. Switch to the report to compare days and inspect order sources. Resize the window or toggle dark mode. The preview uses sample data, makes no network requests and never places an order.

## Native scenes

Four tabs use the [scene examples](scenes.json). In a live chat, the model supplies the data and PicoBot handles layout, theme and local interactions. Ask a question such as “Which time is best for a walk? At 9 am it will be sunny at 18°C, at noon cloudy at 26°C and at 4 pm rainy at 21°C.” The choice to show a card depends on the model.

The four scenes are components. Put one inside the `layout` array of a `render_ui` call or combine it with the other controls. Each needs a `title` and can include a `subtitle`, `note` and `cover` image URL. A plain-text fallback gives other clients and older history a useful summary.

```json
{
  "layout": [{
    "component": "TravelPlan",
    "title": "Kyoto weekend",
    "stops": [
      {"day": "Saturday", "time": "10:00", "title": "Market"},
      {"day": "Sunday", "time": "13:30", "title": "Train home"}
    ]
  }],
  "fallback_text": "Saturday at 10, market. Sunday at 13:30, train home."
}
```

| Scene | Data and interactions |
| --- | --- |
| `Weather` | Supply current `temperature`, `condition`, `rain`, `wind`, up to 12 `details` with label and value, or up to 24 `forecast` entries. Each period has a `label`, the same weather fields and an optional `highlight`. Include units. Local icons include `sun`, `partlyCloudy`, `cloud`, `rain`, `storm`, `snow`, `wind`, `fog` and `night`. |
| `ProductComparison` | Up to 12 `items` with `name`, optional `price`, `image`, `badge`, `summary`, `recommended` and up to 12 `specs` with label and value per item. For buttons supply `selectLabel` and a unique `id` per item. |
| `TravelPlan` | Group `stops` by `day` in first-seen order, or provide `days` with `label` and `stops`. Each stop needs a `title` and can include `time`, `location`, `detail`, `image` and `cost`. Switch between up to 31 days of 24 stops each. |
| `DataDashboard` | Up to 8 `metrics` using Metric properties, an optional `goal` with a numeric `value` and positive `max`, and up to 6 titled `charts` using Chart properties. Tabs switch charts locally. |

With `layout`, supplying a comparison's selection label adds a default `select_option` event. A click sends `selectedId` and `selectedName` with its event context. The agent can discuss trade-offs or continue with the usual tools. A text reply leaves the choices visible. A new layout replaces the source card by default during an interaction. Set `new_card` to `true` for a separate card, or use the returned `surface_id` to update a specific card in this chat.

Use `messages` to bind fields and collections with `@path` or update only selected components. Declare `action.event.name` explicitly for selectable products in this form.

## Compose a custom card

When a single scene does not fit, pass a `layout` array to `render_ui`. The **自由组合** tab runs the actual tool with [layout.json](layout.json) and a local callback. Try submitting an empty form, choosing a group, opening the packing list on the second tab and returning to the first tab. It keeps your edits until submission. The preview simulates the reply locally.

```json
{
  "layout": [
    {"component": "Text", "text": "## Reading group"},
    {"component": "Collapsible", "title": "What should I bring?", "text": "Bring your book and one question."},
    {"component": "TextField", "label": "Name", "field": "name", "required": "Enter your name"},
    {"component": "CheckBox", "label": "I need a copy", "field": "book"},
    {"component": "Button", "text": "Review", "event": "review_signup"}
  ],
  "fallback_text": "Reading group. Send your name and whether you need a copy."
}
```

- Choose exactly one input per call. Use `layout` for a complete inline tree or `messages` for A2UI 1.0 operations. The layout compiler assigns IDs, wraps a group of controls in a card and converts it into the same protocol operations.
- Nest `Row`, `Column`, `Grid`, `List`, `Card` or `Collapsible` via `children`. For switchable groups, use `Tabs` with a `tabs` array containing `title` and `children` per tab. A single-child slot can take `child` with one component or `text` for simple content. A `Modal` takes a string `trigger` and a `content` component.
- Each input needs a `label`. Provide a unique `field` key, otherwise the label becomes its key. Set `value` for an initial value and `required` to an error message for a mandatory response. `ChoicePicker` accepts strings or label/value objects as options and returns an array. A checklist without buttons stays local.
- A `Button` with `text` submits its label and the layout's input values, including edits on other tabs. Put required inputs and their submit button together because the client validates visible inputs. The default event name is `submit_layout`. Set `event` to a custom name, or use `action.event` to add context. Permissions and approvals are the same as for a text request. Use `url` on a button to open an HTTP(S), mailto or telephone link on the device without submitting anything.
- A `Text` component accepts Markdown, including standalone links, emphasis, lists, quotes and tables. For `TextField` use `variant` of `longText`, `number` or `obscured` when appropriate. `DateTimeInput` supports `enableDate` and `enableTime`. An empty field remains unset until a date or time is chosen.
- On a limit error the model can shrink the input and retry. Use `fallback_on_limit: true` on a retry to send only `fallback_text` if the new card still exceeds a limit. Updates preserve the old card on failure.

## Native design and layout

The [card design](../../internal/ui/a2ui/design.go) derives typography, spacing, radii and tile surfaces from the active MyGo theme and the width of the chat column. It applies to saved A2UI messages, compact layouts and native scenes. No styling payload or model request is needed when the user resizes the pane or switches themes.

- Give each input a label. Add a caption for additional information. The renderer preserves both when you supply both.
- Give a leading `Image` the `header` variant for a full-width cover in a card column. Use `smallFeature` beside text.
- A `Row` is a flex row. Child weights share space and the row wraps by default. Use `minItemWidth` in rem to set the wrapping basis or `wrap: false` to keep the items on one line. Choose `Grid` and set `columns` for equal cells.
- Use `accent`, `success`, `warning`, `danger` or the default neutral tone for meaning. Keep units separate from the value. Supply numeric values in table data where possible. A numeric column can also sort formatted counts like `18,600` without changing the displayed text.
- Prefer `Weather` for illustrated forecasts. Icon names accept camel case, snake case and kebab case for recognized glyphs. Examples include `playCircle`, `personAdd`, `schedule`, `podcasts`, `route`, `partlyCloudy`, `flight`, `train`, `hotel`, `restaurant`, `lightbulb` and `thumbUp`. Unknown decorative icons are omitted.

## Try the messages with render_ui

Pass the object in [restaurant.json](restaurant.json) or [report.json](report.json) as the first item in the tool's `messages` array. Supply `fallback_text` for text-only clients. Use a new surface ID for each run.

The [restaurant](restaurant.json) uses the [A2UI 1.0 Basic catalog](https://a2ui.org/concepts/catalogs/). The first `Image` in a card's column is a full-width cover when its variant is `header`. A templated list reuses the same image, description, price and button definitions for each offer. Bind a list with `children: {"path":"/menus","componentId":"offer"}`. Inside that template, `{"@path":"id"}` reads the current menu ID, `{"@path":"/time/0"}` reads the selected slot, and `{"@call":"@index"}` reads the zero-based position.

On a `chooseMenu` event, the preview writes the event context to `/selection` and updates the existing card with [checkout.json](checkout.json). This keeps the chat position and lets the agent replace the form without resending the menu. A button's own `@checks` control its enabled state. A submission validates visible inputs in the relevant list scope. A navigation event without form data can go back even if a required field is empty.

The [report](report.json) uses the built-in `https://picoclaw.dev/a2ui/v1_0/catalog.json` identifier. It includes Basic plus the following PicoClaw components. The renderer resolves both catalogs locally.

| Component | Useful properties |
| --- | --- |
| Grid | `children` accepts IDs or a template. `columns` caps the number of columns at 1–6. `minItemWidth` is the target minimum in rem, default 12. |
| Metric | `label`, `value`, optional `unit`, `detail`, `icon`, `tone` |
| Badge | `text` and `tone` using `accent`, `success`, `warning`, `danger` or `default` |
| Chart | `variant` of `bar`, `line`, `area`, `pie` or `donut`, `labels`, `values` or up to 12 named `series`, `unit`, `stacked`, `showLegend`. Provide one finite number per label. Pie and donut use a single `values` array. |
| Table | `columns` with `id`, `title`, optional `sortable` and `align`, plus `rows`. Set `columns` to control order. With object rows the default is sorted keys. Select a row to inspect its complete contents. An `action.event` receives `row` and the original zero-based `rowIndex`. `selectLabel` names the submit button. |
| Progress, Meter | `label`, `value`, `max`, optional `min`, `unit`, `warning` and `critical` for Meter. A single threshold flags high values. Set `critical` below `warning` for low-value alerts. |
| Collapsible | `title`, `open`, `child` |
| CodeBlock, DiffView | `language` and `title` with `code` and `lineNumbers`, or `oldText` and `newText` with `layout` set to `unified` or `split` |

PicoBot supports the [Pico surface and event messages](../../../docs/reference/gateway-api.md#interactive-cards). Video and audio appear as links. The image URLs in the example load over HTTPS in chat. The preview and its tests use bundled copies.

## Verification

```sh
go test -race -tags goolm ./examples/a2ui ./internal/ui/a2ui
PICOBOT_SNAPSHOT_DIR=/tmp/picobot-cards go test -tags goolm ./examples/a2ui -count=1
```

The gallery tests use mouse, touch and keyboard input at desktop and phone widths. They save PNGs only when the snapshot directory is set.

## Photos

The sample photos are available under the [Unsplash License](https://unsplash.com/license). The counter photo is by [Raymond Yeung](https://unsplash.com/photos/people-are-eating-in-a-japanese-ramen-restaurant-YURQFSvgFDg), the nigiri photo by [Palma Visuals](https://unsplash.com/photos/assorted-nigiri-sushi-on-black-plate-d6IhYcbo84Q) and the rolls photo by [Max Griss](https://unsplash.com/photos/assortment-of-fresh-salmon-sushi-and-rolls-on-a-tray-43KGfYCj_9I).
