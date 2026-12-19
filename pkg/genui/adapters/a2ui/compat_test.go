package a2ui

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sipeed/picoclaw/pkg/genui"
)

func TestModelAndModal(t *testing.T) {
	components := `{"updateComponents":{"surfaceId":"s","components":[{"component":"Modal","id":"root","entryPointChild":"b","contentChild":"c"},{"component":"Button","id":"b","child":"t"},{"component":"Text","id":"t","text":"Open"},{"component":"Text","id":"c","text":"Details"}]}}`
	patch := `{"updateDataModel":{"surfaceId":"s","path":"/person/name","value":"A"}}`
	for _, batch := range []string{components + "," + patch, patch + "," + components} {
		ops, err := DecodeToOps([]byte("[" + batch + "," + patch + "]"))
		if err != nil || len(ops) != 1 || ops[0].Card.Root.Props["trigger"] != "Open" {
			t.Fatal(ops, err)
		}
		if v, _ := genui.GetPointer(ops[0].Card.Data, "/person/name"); v != "A" {
			t.Fatal(v)
		}
		if _, _, err := (genui.Snapshot{}).Apply(ops, "", time.Now()); err != nil {
			t.Fatal(err)
		}
	}
}
func TestListAndSubmit(t *testing.T) {
	card := &genui.CardDoc{Root: genui.Node{Type: "Stack", Each: "/rows", Children: []genui.Node{
		{Type: "Hero", Props: object{"title": "Welcome"}},
		{Type: "Callout", Props: object{"text": "Note"}},
		{Type: "Text", Props: object{"text": object{"@": "/currency"}}},
		{Type: "Button", Props: object{"text": "Buy"}, Action: &genui.Action{Type: "submit", Event: "buy", Payload: object{"code": object{"@": "@item/id"}}}},
	}}}
	msgs, err := EncodeFromCard("s", card)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(msgs)
	for _, bad := range []string{`"@"`, "nil", "Hero", "Callout"} {
		if strings.Contains(string(b), bad) {
			t.Fatal(string(b))
		}
	}
	ops, err := DecodeToOps(b)
	if err != nil {
		t.Fatal(err)
	}
	n := ops[0].Card.Root
	rows := n.Children[0].Children
	if n.Each != "/rows" || len(rows) != 4 || rows[0].Props["text"] != "Welcome" || rows[1].Props["text"] != "Note" || obj(rows[2].Props["text"])["@"] != "/currency" || obj(rows[3].Action.Payload["code"])["@"] != "@item/id" {
		t.Fatal(n)
	}
}
func TestStandardActionIdentity(t *testing.T) {
	i := genui.Item{ID: "s", Revision: 3, InstanceID: "i", Kind: genui.KindCard, Card: &genui.CardDoc{Root: genui.Node{Type: "Button", Props: object{"text": "Save"}, Action: &genui.Action{Type: "submit", Event: "save"}}}}
	s := genui.Snapshot{Items: []genui.Item{i}}
	msgs, err := EncodeFromItem(i)
	if err != nil {
		t.Fatal(err)
	}
	context := obj(obj(msgs[1]["updateComponents"])["components"].([]object)[0]["action"])["context"]
	b, _ := json.Marshal(object{"userAction": object{"surfaceId": "s", "name": "save", "context": context}})
	ev, err := DecodeUserAction(b)
	if err != nil || s.CheckEvent(ev) != nil || len(ev.Payload) != 0 {
		t.Fatal(ev, err)
	}
	if _, err := DecodeUserActionForSnapshot([]byte(`{"userAction":{"surfaceId":"s","actionName":"save"}}`), s); err != nil {
		t.Fatal(err)
	}
	s.Items[0].Revision++
	if _, err := DecodeUserActionForSnapshot(b, s); err == nil {
		t.Fatal("stale action")
	}
}
