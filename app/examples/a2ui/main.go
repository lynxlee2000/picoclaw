// Run with go run -tags goolm ./examples/a2ui from app.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"math"

	"github.com/sipeed/picoclaw/app/internal/client"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/store"
	"github.com/sipeed/picoclaw/app/internal/ui/stage"
	native "github.com/sipeed/picoclaw/app/internal/ui/surface"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	model "github.com/sipeed/picoclaw/pkg/a2ui"
)

//go:embed *.json
var fixtures embed.FS

type gallery struct {
	items                []model.Surface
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
		i, e := model.DecodeSurface([]model.Message{b})
		if e != nil {
			return nil, fmt.Errorf("%s: %w", id, e)
		}
		g.items = append(g.items, i)
	}
	g.states = make([]native.State, len(g.items))
	return g, nil
}
func (g *gallery) view(c *ui.Context) {
	t, _ := theme.Build(g.dark)
	c.SetTheme(t)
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
		ui.Scroll(c.Key(i.SurfaceID)).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Children(func() {
			body := ui.Column(c).FillWidth().Padding(12)
			if !g.expanded {
				body.MaxWidth(t.Rem(40))
			}
			body.Children(func() {
				native.View(c, &g.states[g.index], native.Options{Item: i, Web: g.stage, InStage: g.expanded, OnOpenStage: func() { g.expanded = true }, OnAction: func(e client.Action) {
					args := e.Context
					var path string
					var value any
					switch e.Name {
					case "reset":
						path = ""
						value = map[string]any{"payment": "USD 1816.92", "amount": 320000, "rate": 5.5, "years": 30}
					case "recalculate":
						amount, _ := args["amount"].(float64)
						rate, _ := args["rate"].(float64)
						years, _ := args["years"].(float64)
						rate /= 1200
						path = ""
						value = map[string]any{"amount": amount, "rate": rate * 1200, "years": years, "payment": fmt.Sprintf("USD %.2f", amount*rate/(1-math.Pow(1+rate, -12*years)))}
					case "add":
						path = "/seats"
						seats, _ := args["seats"].(float64)
						value = seats + 1
					default:
						c.Toast(fmt.Sprint(args))
						return
					}
					raw, _ := json.Marshal(map[string]any{"version": "1.0", "updateDataModel": map[string]any{"surfaceId": i.SurfaceID, "path": path, "value": value}})
					next, err := (model.State{Surfaces: []model.Surface{*i}}).Apply([]model.Message{raw}, "", nil)
					if err != nil {
						c.Toast(err.Error())
						return
					}
					*i = next.Surfaces[0]
					c.Invalidate()
				}})
			})
		})
	})
}
func main() {
	g, e := load()
	if e != nil {
		log.Fatal(e)
	}
	if e = mygo.Protocol.Handle("mcpapp", &g.stage.Protocol); e != nil {
		log.Fatal(e)
	}
	mygo.App.WhenReady(func() {
		win := mygo.NewWindow(mygo.WindowOptions{Title: "PicoBot · A2UI", Width: 920, Height: 800, MinWidth: 320, MinHeight: 480, Content: ui.View(g.view)})
		if err := g.stage.Attach(win); err != nil {
			log.Print(err)
		}
	})
	if e = mygo.App.Run(); e != nil {
		log.Fatal(e)
	}
}
