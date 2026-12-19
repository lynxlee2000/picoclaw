// Run with go run -tags goolm ./examples/genui from app.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"log"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	native "github.com/sipeed/picoclaw/app/internal/ui/genui"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	model "github.com/sipeed/picoclaw/pkg/genui"
)

//go:embed *.json
var fixtures embed.FS

type gallery struct {
	items                []model.Item
	states               []native.State
	index                int
	dark, expanded, full bool
	stage                *stage.Controller
}

func load() (*gallery, error) {
	g := &gallery{stage: stage.New(store.NewAppStore(context.Background(), nil, nil))}
	for _, id := range []string{"weather", "mortgage", "compare", "travel", "dashboard", "html", "mermaid", "journey", "orbit", "artifact"} {
		b, e := fixtures.ReadFile(id + ".json")
		if e != nil {
			return nil, e
		}
		var i model.Item
		if e = json.Unmarshal(b, &i); e != nil {
			return nil, e
		}
		op := model.Op{ID: id, Kind: model.OpUpsertCard, Card: i.Card, Canvas: i.Canvas}
		if i.Canvas != nil {
			op.Kind = model.OpUpsertCanvas
		}
		if e = op.Validate(); e != nil {
			return nil, e
		}
		g.items = append(g.items, i)
	}
	g.states = make([]native.State, len(g.items))
	return g, nil
}
func (g *gallery) view(c *ui.Context) {
	t, p := theme.Build(g.dark)
	c.SetTheme(t)
	if g.expanded && g.items[g.index].Canvas != nil {
		g.stage.ViewItem(c, p, &g.full, func() { g.stage.Close(); g.expanded = false }, g.items[g.index], 0)
		return
	}
	ui.Column(c).Fill().Background(t.Background).AlignItems(ui.Center).Children(func() {
		ui.Row(c).FillWidth().Padding(12).AlignItems(ui.Center).Gap(8).Children(func() {
			if g.expanded {
				if ui.Button(c, "←").Clicked() {
					g.expanded = false
				}
				ui.Spacer(c)
			} else {
				ui.ScrollHorizontal(c).Grow(1).MinWidth(0).Children(func() {
					ui.Tabs(c, &g.index, "Weather", "Mortgage", "Compare", "Travel", "Dashboard", "HTML", "Mermaid", "Journey", "Orbit", "Artifact")
				})
			}
			ui.Toggle(c, &g.dark, "◐")
		})
		i := &g.items[g.index]
		ui.Scroll(c.Key(i.ID)).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Children(func() {
			body := ui.Column(c).FillWidth().Padding(12)
			if !g.expanded {
				body.MaxWidth(t.Rem(40))
			}
			body.Children(func() {
				var host native.CanvasHost
				if i.Canvas != nil {
					host = g.stage
					if i.Canvas.Placement == model.PlacementInline && i.Title != "" {
						ui.Text(c, i.Title).Bold()
					}
				}
				native.View(c, &g.states[g.index], native.Options{Item: i, Canvas: host, InStage: g.expanded, OnOpenStage: func() { g.expanded = true }, OnAction: func(e model.ClientEvent) { c.Toast(e.UserMessage) }})
			})
		})
	})
}
func main() {
	g, e := load()
	if e != nil {
		log.Fatal(e)
	}
	if e = mygo.Protocol.Handle("canvas", &g.stage.Protocol); e != nil {
		log.Fatal(e)
	}
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "PicoBot · GenUI", Width: 920, Height: 800, MinWidth: 320, MinHeight: 480, Content: ui.View(g.view)})
		if err := g.stage.Attach(win); err != nil {
			log.Print(err)
		}
	})
	if e = mygo.App.Run(); e != nil {
		log.Fatal(e)
	}
}
