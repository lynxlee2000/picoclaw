// Command a2ui previews native PicoBot cards with no Gateway or model.
// Run from app with go run -tags goolm ./examples/a2ui.
package main

import (
	"embed"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/sipeed/picoclaw/app/internal/ui/a2ui"
	"github.com/sipeed/picoclaw/app/internal/ui/theme"
	proto "github.com/sipeed/picoclaw/pkg/a2ui"
)

//go:embed *.json photos/*.jpg
var files embed.FS

type gallery struct {
	page           int
	dark           bool
	cards          proto.Snapshot
	states         []*a2ui.State
	pictures       map[string]ui.ImageSource
	menu, checkout []proto.ServerMessage
	last           proto.ClientMessage
}

func readMessages(name string) ([]proto.ServerMessage, error) {
	data, err := files.ReadFile(name + ".json")
	if err != nil {
		return nil, err
	}
	return proto.ParseMessages(data)
}

// Compile the example with the same catalog as the Gateway. Previewing
// a layout needs neither the tool registry nor a delivery callback.
func readLayout() ([]proto.ServerMessage, error) {
	raw, err := files.ReadFile("layout.json")
	if err != nil {
		return nil, err
	}
	return compileLayout(raw)
}

func compileLayout(raw []byte) ([]proto.ServerMessage, error) {
	var args struct {
		Layout []any `json:"layout"`
	}
	if err := json.Unmarshal(raw, &args); err != nil {
		return nil, err
	}
	messages, err := proto.CompileLayout(args.Layout, "")
	if err != nil {
		return nil, err
	}
	if err := proto.ValidateMessages(messages); err != nil {
		return nil, err
	}
	return messages, nil
}

func newGallery() (*gallery, error) {
	menu, err := readMessages("restaurant")
	if err != nil {
		return nil, err
	}
	checkout, err := readMessages("checkout")
	if err != nil {
		return nil, err
	}
	report, err := readMessages("report")
	if err != nil {
		return nil, err
	}
	scenes, err := readMessages("scenes")
	if err != nil {
		return nil, err
	}
	layout, err := readLayout()
	if err != nil {
		return nil, err
	}
	cards, _, err := (proto.Snapshot{}).Apply(slices.Concat(menu, report, scenes, layout), "", time.Now())
	if err != nil {
		return nil, err
	}
	g := &gallery{
		cards: cards, menu: menu, checkout: checkout, states: make([]*a2ui.State, len(cards.Cards)),
		pictures: make(map[string]ui.ImageSource),
	}
	for i := range g.states {
		g.states[i] = a2ui.NewState()
		g.states[i].Update(g.cards.Cards[i].Surface)
	}
	// Use the same JSON as render_ui. Only the demo substitutes bundled photos
	// for the public URLs, so the gallery and its tests work offline.
	s := cards.Cards[0].Surface
	for name, src := range map[string]any{
		"counter": s.Components["cover"].Props["url"],
		"nigiri":  map[string]any{"@path": "/menus/0/photo"},
		"rolls":   map[string]any{"@path": "/menus/1/photo"},
	} {
		data, err := files.ReadFile("photos/" + name + ".jpg")
		if err != nil {
			return nil, err
		}
		pic, err := ui.DecodeImage(data)
		if err != nil {
			return nil, err
		}
		g.pictures[s.ResolveString(src, "/")] = pic
	}
	return g, nil
}

// Simulate an agent response using the same message application path. No
// reservation is placed and no data leaves this process.
func (g *gallery) respond(event proto.ClientMessage) error {
	if err := g.cards.CheckEvent(event); err != nil {
		return err
	}
	action := event.Action
	var changes []proto.ServerMessage
	switch action.Name {
	case proto.SubmitLayout:
		fields, _ := action.Context["fields"].(map[string]any)
		changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateComponents: &proto.UpdateComponents{
			SurfaceID: action.SurfaceID, Components: []proto.Component{{ID: "root", Component: "Text", Props: map[string]any{
				"text": fmt.Sprintf("已收到 %s 的模拟报名，未实际提交。", fields["nickname"]),
			}}},
		}})
	case "chooseProduct":
		changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{
			SurfaceID: action.SurfaceID, Path: "/note", Value: fmt.Sprintf("已选择 %s，仅作比较，未下单。", action.Context["selectedName"]),
		}})
	case "chooseMenu":
		changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{
			SurfaceID: action.SurfaceID, Path: "/selection", Value: action.Context,
		}})
		// Keep the selected slot when the form replaces the picker and the
		// user navigates back. Inputs live in a draft until submitted.
		changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{
			SurfaceID: action.SurfaceID, Path: "/time", Value: []any{action.Context["time"]},
		}})
		changes = append(changes, g.checkout...)
	case "back", "confirm":
		changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateComponents: &proto.UpdateComponents{
			SurfaceID: action.SurfaceID, Components: g.menu[0].CreateSurface.Components,
		}})
		if action.Name == "confirm" {
			changes = append(changes, proto.ServerMessage{Version: proto.Version, UpdateDataModel: &proto.UpdateDataModel{
				SurfaceID: action.SurfaceID, Path: "/guest",
			}})
		}
	default:
		return fmt.Errorf("unknown action %q", action.Name)
	}
	next, _, err := g.cards.Apply(changes, "", time.Now())
	if err != nil {
		return err
	}
	g.cards = next
	for i, card := range next.Cards {
		g.states[i].Update(card.Surface)
	}
	g.last = event
	return nil
}

func (g *gallery) view(c *ui.Context) {
	t, _ := theme.Build(g.dark)
	c.SetTheme(t)
	ui.Column(c).Fill().AlignItems(ui.Center).Background(t.Background).Children(func() {
		ui.Row(c).FillWidth().MaxWidth(t.Rem(48)).AlignItems(ui.Center).Padding(t.Space(3), t.Space(4)).Gap(t.Space(2)).Children(func() {
			ui.Tabs(c, &g.page, "晚餐预订", "经营周报", "天气", "商品对比", "行程", "数据看板", "自由组合").
				Label("预览卡片").Grow(1).MinWidth(0).Wrap()
			ui.Toggle(c, &g.dark, "深色")
		})
		s := g.cards.Cards[g.page].Surface
		state := g.states[g.page]
		ui.Scroll(c.Key(s.ID)).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(t.Rem(48)).Padding(t.Space(1), t.Space(4), t.Space(4), t.Space(4)).Children(func() {
				a2ui.View(c, state, a2ui.Options{
					ImageSource: func(url string) ui.ImageSource { return g.pictures[url] },
					OnAction: func(event proto.ClientMessage) {
						if err := g.respond(event); err != nil {
							c.Toast(err.Error())
							return
						}
						if event.Action.Name == "confirm" {
							c.Toast("预览已完成，未提交真实订单")
						}
						c.Invalidate()
					},
				})
			})
		})
	})
}

func main() {
	g, err := newGallery()
	if err != nil {
		log.Fatal(err)
	}
	mygo.App.WhenReady(func() {
		mygo.NewWindow(mygo.WindowOptions{Title: "PicoBot · A2UI 1.0 本地预览", Width: 740, Height: 780, MinWidth: 320, MinHeight: 480, Content: ui.View(g.view)})
	})
	if err := mygo.App.Run(); err != nil {
		log.Fatal(err)
	}
}
