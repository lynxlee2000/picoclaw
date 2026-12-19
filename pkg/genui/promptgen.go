package genui

import "strings"

// ComponentReference uses the same stable order as the schema.
func ComponentReference() string {
	var b strings.Builder
	b.WriteString("Card props (*required, +children). Common")
	write := func(fields []PropSpec) {
		for _, p := range fields {
			b.WriteByte(' ')
			if p.Required {
				b.WriteByte('*')
			}
			b.WriteString(p.Name)
			if len(p.Enum) > 0 {
				b.WriteString("=" + strings.Join(p.Enum, "|"))
			}
		}
	}
	write(commonProps)
	for _, c := range components {
		b.WriteString("\n" + c.Name)
		if c.AllowsChild {
			b.WriteByte('+')
		}
		write(c.Props)
	}
	return b.String()
}

func RenderCardDescription() string {
	return `Render a native card {surface,accent,compact,stage,data,root}. Reuse id to replace or mode patch with patches [{path:"/qty",value:2}] or [{nodeId,node}]. Nodes {type,props,children?,id?,visible?,each?,filter?,checks?,action?}. Initialize props.path in data. Bind {"@":"/qty"}, {"$":"count(/items)"}, {{ /qty * /price }} or @item/@index in each. Button needs action (set,toggle,inc,reset,batch,submit,openUrl,openStage). Chart needs series or data, Diff needs diff or before+after, Callout needs title or text.
` + ComponentReference()
}
