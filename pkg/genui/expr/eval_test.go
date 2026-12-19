package expr

import (
	"reflect"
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

func TestExplicitBindingDefault(t *testing.T) {
	for path, want := range map[string]any{"/missing": 42, "/zero": 0, "/off": false} {
		got, err := Resolve(map[string]any{"@": path, "default": 42}, map[string]any{"zero": 0, "off": false})
		if err != nil || got != want {
			t.Errorf("%s: %v %v", path, got, err)
		}
	}
}

func TestPointerHyphensAndEscapes(t *testing.T) {
	v, e := Resolve("{{ /first-name }}", map[string]any{"first-name": "Joe"})
	if e != nil || v != "Joe" {
		t.Fatal(v, e)
	}
	v, e = Eval(`'it\'s \\ ok\n\t世界'`, nil)
	if e != nil || v != "it's \\ ok\n\t世界" {
		t.Fatal(v, e)
	}
	if _, e = Eval(`'\q'`, nil); e == nil {
		t.Fatal("invalid escape")
	}
}

func TestCollectionBindings(t *testing.T) {
	rows := []any{map[string]any{"n": 4}, map[string]any{"n": -2}}
	data := map[string]any{"rows": rows, "selected": 1, "a": []any{2, 0, 3}, "big": make([]any, MaxSteps), "empty": []any{}}
	for src, want := range map[string]any{
		"at(/rows, /selected, 'n')": -2, "at(/rows,-2)": rows[0], "at(/a, -1)": 3, "at(/a,3)": nil, "at(/a,-4)": nil, "at(/a,null)": nil, "at(/rows,0,'absent')": nil,
		"slice(/a,-2)": []any{0, 3}, "slice(/a,-99,-1)": []any{2, 0}, "slice(/a,2,1)": []any{}, "slice(/a,1,99)": []any{0, 3}, "slice(/a,1,null)": []any{0, 3},
		"minOf(/rows,'n')": -2., "maxOf(/rows,'n')": 4., "minOf(/a)": 0., "maxOf(/a)": 3., "minOf(/empty)": nil, "maxOf(/empty)": nil, "minOf(null)": nil, "maxOf(null)": nil,
		"contains('École','éC')": true, "contains('École',null)": false, "contains(/a,2)": true, "contains(/a,'2')": false, "contains(/rows,at(/rows,0))": true,
		"coalesce(null,'',/empty,false,3)": false, "coalesce('',0,1)": 0., "coalesce(null,' ')": nil, "coalesce(at(/a,9),'none')": "none",
	} {
		if got, err := Eval(src, data); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %v, %v, want %v", src, got, err, want)
		}
	}
	for _, src := range []string{"at(/a)", "at(/a,1.2)", "slice(/a,0,1,2)", "coalesce()", "contains(/big,1)", "minOf(/big)", "maxOf(/big)"} {
		if _, err := Eval(src, data); err == nil {
			t.Error(src)
		}
	}
}
