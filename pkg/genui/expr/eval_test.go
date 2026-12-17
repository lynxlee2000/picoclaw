package expr

import (
	"strings"
	"testing"
)

func TestBindings(t *testing.T) {
	data := map[string]any{"qty": 2, "items": []any{map[string]any{"n": 2, "ok": true}, map[string]any{"n": 4}}}
	for s, want := range map[string]any{
		"(/qty * 3 + 2) / 4": 2.0, "false && 1 / 0": false, "true || 1/0": true, "!false && /qty >= 2 ? 7 : 1/0": 7.0,
		"round(1.234,2)": 1.23, "floor(1.8)+ceil(1.1)+abs(-3)": 6.0, "clamp(pow(2,3),min(2,1),max(3,4))": 4.0,
		"5%2": 1.0, "count(/items)": 2.0, "avg(/items,'n')": 3.0, "sum(/items,'n')": 6.0, "filterCount(/items,'ok',true)": 1.0,
		"formatPercent(0.25,1)": "25.0%", "formatCurrency(2,'USD')": "USD 2.00", "formatDate('2026-01-02','yyyy/MM/dd')": "2026/01/02",
		"required(' ')": false, "email('me@example.org')": true, "length('你好',2,2)": true, "numeric('5',1,6)": true, "regex('abc','^a')": true,
	} {
		got, e := Eval(s, data)
		if e != nil || got != want {
			t.Errorf("%s got %v %v want %v", s, got, e, want)
		}
	}
	scope := Scope{Data: data, Item: map[string]any{"name": "Lee"}, Index: 2}
	if v, e := scope.Resolve("{{ @index }} {{ @item/name }} ×{{formatNumber(/qty,0)}}"); e != nil || v != "2 Lee ×2" {
		t.Fatal(v, e)
	}
	if v, e := scope.Resolve(map[string]any{"@": "@item/name"}); e != nil || v != "Lee" {
		t.Fatal(v, e)
	}
}

func TestRejectUnsafe(t *testing.T) {
	for _, s := range []string{"1/0", "0%0", "pow(-1,0.5)", "1e999", "exec('x')", "1;2", "regex('x','[')", "false ||", "formatNumber(1,9000000)", strings.Repeat("!", MaxDepth+1) + "true", "sum(/huge)", strings.Repeat("1+", MaxSteps) + "1"} {
		if _, e := Eval(s, map[string]any{"huge": make([]any, MaxSteps+1)}); e == nil {
			t.Errorf("accepted %.40s", s)
		}
	}
}
