---
name: genui-workspace
description: Group related content and reveal detail on demand.
---
Use Stack for vertical reading, Grid for wrapping tiles, ScrollRow for a horizontal collection. Use Tabs to change the visible child and Collapsible for optional details. Modal needs a trigger. Keep one focal point. Use Divider sparingly. Table requires columns and rows. Code takes code and language. Diff takes before and after or diff. Use Timeline items with title and detail for ordered events.

```json
{"data":{"tab":0},"root":{"type":"Tabs","props":{"labels":["Summary","Details"],"path":"/tab"},"children":[{"type":"Text","props":{"text":"Ready"}},{"type":"Collapsible","props":{"title":"Steps"},"children":[{"type":"Timeline","props":{"items":[{"title":"Build","detail":"Passed"}]}}]}]}}
```

Use a detail modal for long changes. Keep the summary outside it.

```json
{"root":{"type":"Stack","children":[
{"type":"Table","props":{"columns":[{"key":"name","label":"Task"}],"rows":[{"name":"Build"}]}},
{"type":"Divider"},
{"type":"ScrollRow","children":[{"type":"Code","props":{"language":"text","code":"Build passed"}}]},
{"type":"Modal","props":{"trigger":"See changes","title":"Changes"},"children":[{"type":"Diff","props":{"before":"draft","after":"ready"}}]}
]}}
```

## Summary and Comparison Blocks

Use Hero for the headline, KeyValue for facts, Comparison for parallel choices and MediaList for illustrated rows. Avoid repeating headings.

```json
{"root":{"type":"Grid","props":{"minWidth":140,"gap":"sm"},"children":[{"type":"Hero","props":{"title":"Build"}},{"type":"KeyValue","props":{"items":[{"label":"Status","value":"Ready"}]}}]}}
```

```json
{"root":{"type":"Stack","children":[{"type":"Comparison","props":{"columns":[{"title":"Short"},{"title":"Long"}],"rows":[{"label":"Time","values":["1h","2h"]}]}},{"type":"MediaList","props":{"items":[{"title":"Guide","subtitle":"Overview"}]}}]}}
```

## Interactive Workspace Controls and Tables

Initialize each path in data. A local selection updates sibling bindings immediately. Add an action only when the selection needs another effect.

- Split takes exactly two children. dir defaults to row and stacks on narrow cards. Use col for resizable top and bottom panes. ratio sets the first share (0.15–0.85, default 0.35). height defaults to 20 rem (values below 40 use rem, larger values use DIPs). minA and minB are minimum pane sizes in DIPs.
- Tree items need unique string id and label. Optional subtitle, badge, icon, open and recursive children describe each branch. Keep to 10 levels and 384 nodes. searchable filters and expands matching branches. path stores the selected id. Actions receive @item and its sibling @index.
- Accordion items need title and optionally id, subtitle and badge. Supply one child per header or put text on every item. path stores the open id (zero-based index without id) or null. With multiple enabled it stores an array.
- Breadcrumbs items are strings or objects with label and optional value. Clicking an ancestor writes its value or index to path and runs the action with @item and @index. The last item is the current page.
- Popover needs a trigger label. Use icon for a glyph, open for initial visibility and path for a boolean binding. Put the panel content in children. Escape or an outside press closes it.
- Table path stores the original row index even after sorting or filtering. Use rowKey for a unique field instead. MediaList path and itemKey work the same way and keep the separate row action button. Use at(/rows,/selected,'field') with an index, or compare a key in a visible expression.
- Table supports searchable, sortable and compact. Give columns a key and label. Choose type text, number, percent (fraction), badge, progress (0–100), sparkline (number array) or link (URL or {text,url}). Set align to start, center or end. Numbers and percentages default to end. Optional unit adds a short suffix, precision sets 0–12 decimal places, width hints at DIPs and tone sets the default cell color (default, muted, accent, success, warning or danger).

```json
{"data":{"selected":0,"tasks":[{"name":"Draft","done":0.75,"detail":"Review the outline"},{"name":"Publish","done":0.25,"detail":"Check the links"}]},"root":{"type":"Split","props":{"ratio":0.55},"children":[
{"type":"Table","props":{"path":"/selected","sortable":true,"compact":true,"columns":[{"key":"name","label":"Task"},{"key":"done","label":"Complete","type":"percent","precision":0}],"rows":{"@":"/tasks"}}},
{"type":"Text","props":{"text":{"$":"at(/tasks,/selected,'detail')"}}}
]}}
```

```json
{"data":{"page":"docs","help":false},"root":{"type":"Stack","children":[
{"type":"Breadcrumbs","props":{"items":[{"label":"Library","value":"docs"},"Files"],"path":"/page"}},
{"type":"Tree","props":{"searchable":true,"path":"/page","items":[{"id":"docs","label":"Documents","open":true,"children":[{"id":"intro","label":"Introduction"}]}]}},
{"type":"Text","props":{"text":{"$":"/page == 'intro' ? 'Start with the overview.' : 'Choose a document.'"}}},
{"type":"Popover","props":{"trigger":"Help","path":"/help"},"children":[{"type":"Accordion","props":{"items":[{"title":"How do I search?","text":"Enter part of a title."}]}}]}
]}}
```
