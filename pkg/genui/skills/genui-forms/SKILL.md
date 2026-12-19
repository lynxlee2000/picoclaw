---
name: genui-forms
description: Collect input and bind local controls.
---
Initialize every path in card data. Use TextField for strings, Choice with options for alternatives, Switch or CheckBox for booleans, Slider or Stepper for bounded numbers and DateTime for date, time or datetime. Provide a label. Bind derived text and visibility locally. Use Button with action set, toggle, inc, reset or batch for local changes. Reserve submit for agent work, with an event and a small payload. Avoid submitting sensitive data.

```json
{"data":{"count":2,"show":true},"root":{"type":"Stack","children":[{"type":"Switch","props":{"label":"Include copies","path":"/show"}},{"type":"Stepper","visible":{"@":"/show"},"props":{"path":"/count","label":"Copies","min":1,"max":8,"step":1}},{"type":"Button","props":{"text":"Review"},"action":{"type":"submit","event":"review","payload":{"copies":{"$":"/show ? /count : 0"}}}}]}}
```

Bind related controls to independent paths. Keep the visible set short.

```json
{"data":{"query":"","mode":"All","active":true,"limit":10,"date":"2026-01-01"},"root":{"type":"Stack","children":[
{"type":"TextField","props":{"path":"/query","label":"Search"}},
{"type":"Choice","props":{"path":"/mode","options":["All","Recent"]}},
{"type":"CheckBox","props":{"path":"/active","label":"Active only"}},
{"type":"Slider","props":{"path":"/limit","min":1,"max":20,"step":1,"label":"Limit"}},
{"type":"DateTime","props":{"kind":"date","label":"Since","path":"/date"}}
]}}
```

## Rich Controls and Editable Code/Diff

Give each control a label and initialize its path. Use disabled to pause input. For options, supply strings or {label,value} with distinct labels and scalar values.

- RangeSlider binds path to {min,max} or [low,high], or binds two numbers via minPath and maxPath. Set min, max, optional positive step and unit.
- Combobox filters options as you type. Set allowCustom:true to accept other text. TokenField edits a string array, with optional string suggestions. Both accept placeholder.
- Calendar binds a YYYY-MM-DD string. Optional minDate and maxDate are inclusive.
- NumberInput takes min, max, step, unit and precision (0–12 decimal places, default step 10^−precision). For exact decimals initialize a string or set decimal:true. A string preserves all digits.
- Rating uses path for whole stars or value for display. Set readOnly to lock a bound rating. max defaults to 5 (1–10).
- ColorPicker edits #RRGGBB or #RRGGBBAA. Set inline:true to embed the picker.
- ToggleGroup selects one option or an array with multiple:true. Options can include an icon.

Filter locally by changing the endpoints of a slice.

```json
{"data":{"items":["A","B","C","D"],"from":0,"to":2},"root":{"type":"Stack","children":[
{"type":"RangeSlider","props":{"label":"Window","minPath":"/from","maxPath":"/to","min":0,"max":4,"step":1}},
{"type":"NumberInput","props":{"path":"/to","label":"End","min":{"@":"/from"},"max":4,"step":1}},
{"type":"Text","props":{"text":"Selected {{count(slice(/items, /from, /to))}}"}}
]}}
```

For editable Code or Diff set editable:true and path to a draft string. Code reads it in place of code. Diff compares before with the editable draft (mode unified or split). Use reset to discard edits and a separate button to submit.

```json
{"data":{"draft":"size = 4"},"root":{"type":"Stack","children":[
{"type":"Code","props":{"language":"toml","editable":true,"path":"/draft"}},
{"type":"Diff","props":{"before":"size = 2","editable":true,"path":"/draft"}},
{"type":"Button","props":{"text":"Restore"},"action":{"type":"reset","path":"/draft"}}
]}}
```
