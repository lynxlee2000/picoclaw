// Package expr evaluates bounded, side-effect-free Card bindings.
package expr

import (
	"errors"
	"fmt"
	"math"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	MaxSteps = 4096
	MaxDepth = 32
	maxBytes = 64 << 10
)

type Scope struct {
	Data  any
	Item  any
	Index int
}

type parser struct {
	Scope
	s      string
	steps  int
	check  bool
	visit  func(string)
}

var invalid = errors.New("invalid or over-budget expression")

func (p *parser) step(n int) {
	p.steps += n
	if p.steps > MaxSteps {
		panic(invalid)
	}
}

func (p *parser) get(path string) any {
	if p.visit != nil {
		p.visit(path)
	}
	root := p.Data
	if path == "@index" {
		return float64(p.Index)
	}
	if path == "@item" || strings.HasPrefix(path, "@item/") {
		root = p.Item
		path = path[5:]
	}
	if _, err := Tokens(path); err != nil {
		panic(invalid)
	}
	v, _ := Get(root, path)
	return v
}

func Eval(s string, data any) (any, error) { return Scope{Data: data}.Resolve(map[string]any{"$": s}) }

func Resolve(v, data any) (any, error) { return Scope{Data: data}.Resolve(v) }

// VisitPaths parses a binding without evaluating it, including inactive branches.
func VisitPaths(v any, visit func(string)) error {
	_, err := (&parser{check: true, visit: visit}).resolve(v)
	return err
}

func Check(v any) error { _, e := (&parser{check: true}).resolve(v); return e }

func (s Scope) Resolve(v any) (any, error) { return (&parser{Scope: s}).resolve(v) }

func (p *parser) resolve(v any) (out any, err error) {
	defer func() {
		if r := recover(); r != nil {
			err = invalid
			out = nil
		}
	}()
	switch x := v.(type) {
	case map[string]any:
		if a, ok := x["@"]; ok {
			fallback, hasDefault := x["default"]
			if len(x) != 1 && (len(x) != 2 || !hasDefault) {
				panic(invalid)
			}
			value := p.get(a.(string))
			if value == nil {
				return fallback, nil
			}
			return value, nil
		}
		if len(x) > 1 && x["$"] != nil {
			panic(invalid)
		}
		if a, ok := x["$"]; ok {
			return p.eval(a.(string)), nil
		}
	case string:
		if !strings.Contains(x, "{{") {
			return x, nil
		}
		var b strings.Builder
		for {
			before, tail, ok := strings.Cut(x, "{{")
			b.WriteString(before)
			if b.Len() > maxBytes {
				panic(invalid)
			}
			if !ok {
				break
			}
			s, rest, ok := strings.Cut(tail, "}}")
			if !ok {
				panic(invalid)
			}
			val := p.eval(s)
			if val != nil {
				fmt.Fprint(&b, val)
			}
			if b.Len() > maxBytes {
				panic(invalid)
			}
			x = rest
		}
		return b.String(), nil
	}
	return v, nil
}

func (p *parser) eval(s string) any {
	if len(s) > 8192 {
		panic(invalid)
	}
	p.s = strings.TrimSpace(s)
	v := p.parse(1, 0, !p.check)
	if p.s != "" {
		panic(invalid)
	}
	return v
}

func (p *parser) take(s string) bool {
	if strings.HasPrefix(p.s, s) {
		p.s = strings.TrimSpace(p.s[len(s):])
		return true
	}
	return false
}

func (p *parser) need(s string) {
	if !p.take(s) {
		panic(invalid)
	}
}

var prec = map[string]int{"||": 2, "&&": 3, "==": 4, "!=": 4, "<": 5, "<=": 5, ">": 5, ">=": 5, "+": 6, "-": 6, "*": 7, "/": 7, "%": 7}
var atom = regexp.MustCompile(`^(?:[0-9]+(?:\.[0-9]+)?(?:[eE][+-]?[0-9]+)?|[a-zA-Z_][a-zA-Z_0-9]*|(?:@item|@index|/)[^\s(),?:+*%<>=!&|]*|"(?:[^"\\]|\\.)*"|'(?:[^'\\]|\\.)*')`)

func (p *parser) parse(level, depth int, run bool) any {
	p.step(1)
	if depth > MaxDepth {
		panic(invalid)
	}
	var v any
	switch {
	case p.take("("):
		v = p.parse(1, depth+1, run)
		p.need(")")
	case p.take("!"):
		x := p.parse(8, depth+1, run)
		if run {
			v = !x.(bool)
		}
	case p.take("-"):
		x := p.parse(8, depth+1, run)
		if run {
			v = -num(x)
		}
	default:
		t := atom.FindString(p.s)
		if t == "" {
			panic(invalid)
		}
		p.need(t)
		switch {
		case t == "true" || t == "false":
			v = t == "true"
		case t == "null":
		case t[0] == '/' || t[0] == '@':
			v = p.get(t)
		case t[0] == '"' || t[0] == 39:
			if t[0] == 39 {
				var b strings.Builder
				for rest := t[1 : len(t)-1]; len(rest) > 0; {
					ch, multi, tail, err := strconv.UnquoteChar(rest, 39)
					if err != nil {
						panic(invalid)
					}
					if multi {
						b.WriteRune(ch)
					} else {
						b.WriteByte(byte(ch))
					}
					rest = tail
				}
				v = b.String()
				break
			}
			var e error
			v, e = strconv.Unquote(t)
			if e != nil {
				panic(invalid)
			}
		case t[0] >= '0' && t[0] <= '9':
			v = num(t)
		default:
			p.need("(")
			var a []any
			if !p.take(")") {
				for {
					a = append(a, p.parse(1, depth+1, run))
					if p.take(")") {
						break
					}
					p.need(",")
				}
			}
			bounds, ok := arity[t]
			if !ok || len(a) < bounds[0] || len(a) > bounds[1] {
				panic(invalid)
			}
			if run {
				v = p.call(t, a)
			}
		}
	}
	for {
		if level == 1 && p.take("?") {
			yes := run && v.(bool)
			a := p.parse(1, depth+1, yes)
			p.need(":")
			b := p.parse(1, depth+1, run && !yes)
			if yes {
				return a
			}
			return b
		}
		if len(p.s) == 0 {
			break
		}
		op := p.s[:1]
		if len(p.s) > 1 && prec[p.s[:2]] != 0 {
			op = p.s[:2]
		}
		if prec[op] < level {
			break
		}
		p.need(op)
		skip := !run || op == "&&" && !v.(bool) || op == "||" && v.(bool)
		r := p.parse(prec[op]+1, depth+1, !skip)
		if !skip {
			v = binary(op, v, r)
		}
	}
	if f, ok := v.(float64); ok {
		finite(f)
	}
	return v
}

func finite(f float64) float64 {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		panic(invalid)
	}
	return f
}

func number(v any) (float64, bool) {
	switch v.(type) {
	case float64, float32, int, int32, int64, uint64, string:
	default:
		return 0, false
	}
	f, e := strconv.ParseFloat(fmt.Sprint(v), 64)
	return f, e == nil && !math.IsInf(f, 0) && !math.IsNaN(f)
}

func num(v any) float64 {
	f, ok := number(v)
	if !ok {
		panic(invalid)
	}
	return f
}

func equal(a, b any) bool {
	if reflect.DeepEqual(a, b) {
		return true
	}
	if _, ok := a.(string); ok {
		return false
	}
	if _, ok := b.(string); ok {
		return false
	}
	x, u := number(a)
	y, v := number(b)
	return u && v && x == y
}

func binary(op string, a, b any) any {
	switch op {
	case "&&", "||":
		return b.(bool)
	case "==":
		return equal(a, b)
	case "!=":
		return !equal(a, b)
	}
	x, y := num(a), num(b)
	switch op {
	case "+":
		return finite(x + y)
	case "-":
		return finite(x - y)
	case "*":
		return finite(x * y)
	case "/":
		return finite(x / y)
	case "%":
		return finite(math.Mod(x, y))
	case "<":
		return x < y
	case "<=":
		return x <= y
	case ">":
		return x > y
	default:
		return x >= y
	}
}

var arity = map[string][2]int{
	"abs":            {1, 1},
	"at":             {2, 3},
	"slice":          {2, 3},
	"minOf":          {1, 2},
	"maxOf":          {1, 2},
	"contains":       {2, 2},
	"coalesce":       {1, MaxSteps},
	"round":          {1, 2},
	"ceil":           {1, 1},
	"floor":          {1, 1},
	"min":            {1, MaxSteps},
	"max":            {1, MaxSteps},
	"pow":            {2, 2},
	"clamp":          {3, 3},
	"count":          {1, 1},
	"sum":            {1, 2},
	"avg":            {1, 2},
	"filterCount":    {3, 3},
	"formatNumber":   {1, 2},
	"formatPercent":  {1, 2},
	"formatCurrency": {2, 2},
	"formatDate":     {2, 2},
	"required":       {1, 1},
	"email":          {1, 1},
	"numeric":        {1, 3},
	"length":         {1, 3},
	"regex":          {2, 2},
}
var email = regexp.MustCompile(`^[^@\s]+@[^@\s]+\.[^@\s]+$`)

func (p *parser) call(fn string, a []any) any {
	v := a[0]
	switch fn {
	case "coalesce":
		for _, x := range a {
			switch y := x.(type) {
			case nil:
				continue
			case string:
				if strings.TrimSpace(y) == "" {
					continue
				}
			case []any:
				if len(y) == 0 {
					continue
				}
			case map[string]any:
				if len(y) == 0 {
					continue
				}
			}
			return x
		}
		return nil
	case "contains":
		switch x := v.(type) {
		case string:
			needle, ok := a[1].(string)
			if !ok {
				return false
			}
			p.step((len(x) + len(needle)) / 16)
			return strings.Contains(strings.ToLower(x), strings.ToLower(needle))
		case []any:
			p.step(len(x))
			for _, item := range x {
				if equal(item, a[1]) {
					return true
				}
			}
			return false
		}
		return false
	case "at", "slice":
		arr, _ := v.([]any)
		index := func(x any) int {
			n, ok := number(x)
			if !ok || math.Trunc(n) != n {
				panic(invalid)
			}
			size := float64(len(arr))
			if n < 0 {
				n += size
			}
			return int(max(-1, min(size, n)))
		}
		if a[1] == nil {
			return nil
		}
		i := index(a[1])
		if fn == "at" {
			if i < 0 || i >= len(arr) {
				return nil
			}
			if len(a) == 3 {
				row, _ := arr[i].(map[string]any)
				return row[a[2].(string)]
			}
			return arr[i]
		}
		i = max(i, 0)
		j := len(arr)
		if len(a) == 3 && a[2] != nil {
			j = max(i, index(a[2]))
		}
		return arr[i:j:j]
	case "required":
		return v != nil && !(reflect.ValueOf(v).Kind() == reflect.Slice && reflect.ValueOf(v).Len() == 0) && strings.TrimSpace(fmt.Sprint(v)) != ""
	case "email":
		return email.MatchString(v.(string))
	case "regex":
		pat := a[1].(string)
		if len(pat) > 512 {
			panic(invalid)
		}
		ok, e := regexp.MatchString(pat, v.(string))
		if e != nil {
			panic(invalid)
		}
		return ok
	case "numeric", "length":
		n, ok := number(v)
		if fn == "length" {
			switch x := v.(type) {
			case string:
				n, ok = float64(utf8.RuneCountInString(x)), true
			case []any:
				n, ok = float64(len(x)), true
			default:
				return false
			}
		}
		return ok && (len(a) < 2 || n >= num(a[1])) && (len(a) < 3 || n <= num(a[2]))
	case "formatDate":
		t, e := time.Parse(time.RFC3339, v.(string))
		if e != nil {
			t, e = time.Parse(time.DateOnly, v.(string))
			if e != nil {
				panic(invalid)
			}
		}
		return t.Format(strings.NewReplacer("YYYY", "2006", "yyyy", "2006", "MM", "01", "DD", "02", "dd", "02", "HH", "15", "mm", "04", "ss", "05").Replace(a[1].(string)))
	case "count", "sum", "avg", "filterCount", "minOf", "maxOf":
		arr, ok := v.([]any)
		if !ok {
			if fn == "minOf" || fn == "maxOf" {
				return nil
			}
			panic(invalid)
		}
		if fn == "count" {
			return float64(len(arr))
		}
		p.step(len(arr))
		var total float64
		if len(arr) == 0 && (fn == "minOf" || fn == "maxOf") {
			return nil
		}
		for i, x := range arr {
			if len(a) > 1 {
				x = x.(map[string]any)[a[1].(string)]
			}
			if fn == "minOf" || fn == "maxOf" {
				n := num(x)
				if i == 0 || fn == "minOf" && n < total || fn == "maxOf" && n > total {
					total = n
				}
			} else if fn == "filterCount" {
				if equal(x, a[2]) {
					total++
				}
			} else {
				total += num(x)
			}
		}
		if fn == "avg" && len(arr) > 0 {
			total /= float64(len(arr))
		}
		return finite(total)
	}
	x := num(v)
	switch fn {
	case "floor":
		return math.Floor(x)
	case "ceil":
		return math.Ceil(x)
	case "abs":
		return math.Abs(x)
	case "pow":
		return finite(math.Pow(x, num(a[1])))
	case "min", "max":
		for _, v := range a[1:] {
			if fn == "min" {
				x = min(x, num(v))
			} else {
				x = max(x, num(v))
			}
		}
		return x
	case "clamp":
		return min(max(x, num(a[1])), num(a[2]))
	case "formatCurrency":
		return a[1].(string) + " " + strconv.FormatFloat(x, 'f', 2, 64)
	}
	d := 0
	if len(a) > 1 {
		d = int(num(a[1]))
	}
	if d < 0 || d > 12 {
		panic(invalid)
	}
	if fn == "round" {
		m := math.Pow10(d)
		return finite(math.Round(x*m) / m)
	}
	suffix := ""
	if fn == "formatPercent" {
		x = finite(x * 100)
		suffix = "%"
	}
	return strconv.FormatFloat(x, 'f', d, 64) + suffix
}
