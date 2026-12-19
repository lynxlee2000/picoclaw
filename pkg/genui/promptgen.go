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
	var names []string
	for _, c := range components {
		if c.Pack == PackCore {
			names = append(names, c.Name)
		}
	}
	return `Default for interactive UI. Native card {data,root}. Nodes {type,props,children?,id?,action?}. Initialize paths in data. Bind {"@":"/n"} or {"$":"count(/items)"}. Button needs action, e.g. {"type":"toggle","path":"/on"}. Reuse id to replace or mode=patch with patches [{path,value}] or [{nodeId,node}]. Core: ` + strings.Join(names, ", ") + ". Use read_genui_skill for available genui-* packs."
}
