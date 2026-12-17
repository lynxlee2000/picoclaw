package expr

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var ErrPath = errors.New("invalid JSON pointer")

func Tokens(p string) ([]string, error) {
	if p == "" {
		return nil, nil
	}
	if len(p) > 4096 || p[0] != '/' || strings.Count(p, "/") > 64 {
		return nil, ErrPath
	}
	a := strings.Split(p[1:], "/")
	for j, t := range a {
		for i := 0; i < len(t); i++ {
			if t[i] == '~' {
				i++
				if i == len(t) || t[i] != '0' && t[i] != '1' {
					return nil, ErrPath
				}
			}
		}
		a[j] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return a, nil
}

func Get(v any, p string) (any, bool) {
	a, e := Tokens(p)
	if e != nil {
		return nil, false
	}
	for _, k := range a {
		switch x := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = x[k]
			if !ok {
				return nil, false
			}
		case []any:
			i, e := strconv.Atoi(k)
			if e != nil || strconv.Itoa(i) != k || i < 0 || i >= len(x) {
				return nil, false
			}
			v = x[i]
		default:
			return nil, false
		}
	}
	return v, true
}

func Set(v any, a []string, value any) (any, error) {
	if len(a) == 0 {
		return value, nil
	}
	k := a[0]
	if v == nil {
		v = map[string]any{}
	}
	switch x := v.(type) {
	case map[string]any:
		y := maps.Clone(x)
		if y == nil {
			y = map[string]any{}
		}
		z, e := Set(x[k], a[1:], value)
		y[k] = z
		return y, e
	case []any:
		i, e := strconv.Atoi(k)
		if e != nil || strconv.Itoa(i) != k || i < 0 || i >= len(x) {
			return nil, ErrPath
		}
		y := slices.Clone(x)
		y[i], e = Set(x[i], a[1:], value)
		return y, e
	}
	return nil, ErrPath
}
