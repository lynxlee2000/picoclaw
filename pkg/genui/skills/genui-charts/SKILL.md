---
name: genui-charts
description: Compose native charts and local data readouts.
---
Use Chart for indexed comparisons, trends, and shares. Prefer HTML canvas only for custom geometry, free x coordinates or simulations when render_canvas offers html. Supply a complete card in render_card and summarize the result in fallback_text.

Chart requires kind (bar, line, area, pie, donut, sparkline) and either data (numbers or {label,value} rows) or series (arrays or {name,accent,data} with values as an alias). Use matching labels across series. Use one positive series for pie or donut. Keep sparklines small. Use stacked for additive series. referenceLine accepts a number or {value,label}.

```json
{"root":{"type":"Chart","props":{"kind":"bar","labels":["A","B"],"series":[{"name":"Completed","values":[4,8]},{"name":"Pending","data":[3,1]}],"stacked":true,"referenceLine":{"value":9,"label":"Target"}}}}
```

## Axes, Layers, Overlays and Selection

Add scatter for independent observations or range for intervals. All Cartesian layers share zero-based x indices. Choose distinct accents from brand, blue, emerald, amber, rose, violet, slate. Use tone default, muted, accent, success, warning or danger for overlays.

- yAxis and yAxisRight accept min, max, zeroBaseline (boolean), scale (linear, log, symlog), unit (short suffix), ticks (integer density hint, 1–100), format (number, percent for fractions, compact). Bars include zero by default. Other layers fit their data. Use log on positive data and symlog across zero. Invalid log domains fall back to linear. xAxis accepts ticks and label.
- curve is linear, smooth or step. Each series may override curve, axis (left or right) and type (line, area, bar, scatter, range). Supply range as low and high arrays or data containing [low,high] pairs or {low,high} objects. Keep low <= high. stackMode none, standard or normalized overrides stacked. Stack comparable layers per axis. Avoid mixing unrelated units on one axis.
- referenceLines entries require value and optionally axis (left or right), label, tone. bands entries require from < to, optionally axis (x or y), yAxis (left or right), label, tone. annotations require index and label, optionally value, axis (left or right), tone. autoExtrema marks the primary series minimum and maximum.
- Bind path to an initialized index or null. Selection updates sibling bindings locally. at(array,index) returns an item or null, at(array,index,'field') reads its field. Negative indices count from the end. slice(array,from,to) clamps bounds and excludes to (omit for the rest). minOf and maxOf take an array and optional field name. contains matches substrings case-insensitively or array members by equality. coalesce skips null and empty values, preserving zero and false.

```json
{"data":{"selected":0,"rows":[{"name":"North"},{"name":"South"},{"name":"West"}]},"root":{"type":"Stack","children":[
{"type":"Hero","props":{"title":{"$":"coalesce(at(/rows,/selected,'name'),'Choose a site')"}}},
{"type":"Chart","props":{"kind":"line","path":"/selected","labels":["N","S","W"],"curve":"smooth","stackMode":"none","xAxis":{"label":"Site","ticks":3},"yAxis":{"unit":"ms","scale":"linear","min":5,"max":25,"ticks":4,"zeroBaseline":false,"format":"number"},"yAxisRight":{"scale":"log","zeroBaseline":false,"format":"compact"},"series":[{"name":"Duration","data":[12,18,14]},{"type":"range","curve":"linear","low":[8,14,10],"high":[15,22,16],"accent":"blue"},{"type":"bar","axis":"right","name":"Samples","data":[100,1000,200],"accent":"slate"}],"referenceLines":[{"value":20,"axis":"left","label":"Limit","tone":"warning"}],"bands":[{"axis":"x","from":0,"to":1,"label":"Trial"},{"axis":"y","yAxis":"left","from":8,"to":12,"tone":"success"}],"annotations":[{"index":1,"label":"Repeat","value":18,"axis":"left","tone":"accent"}],"autoExtrema":true}}
]}}
```
