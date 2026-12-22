package a2ui

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"strings"
)

var ErrPath = errors.New("invalid JSON pointer")

func unsafeKey(key string) bool {
	return key == "__proto__" || key == "constructor" || key == "prototype"
}
func tokens(p string) ([]string, error) {
	if p == "" || p == "/" {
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
		// The Web SDK drops empty segments. Reject ambiguous pointers so
		// validation and rendering always address the same value.
		if t == "" || unsafeKey(t) {
			return nil, ErrPath
		}
		a[j] = strings.ReplaceAll(strings.ReplaceAll(t, "~1", "/"), "~0", "~")
	}
	return a, nil
}

func lookup(v any, p string) (any, bool) {
	a, e := tokens(p)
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

func setPointer(v any, a []string, value any) (any, error) {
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
		if len(a) == 1 && value == nil {
			delete(y, k)
			return y, nil
		}
		z, e := setPointer(x[k], a[1:], value)
		y[k] = z
		return y, e
	case []any:
		i, e := strconv.Atoi(k)
		if e != nil || strconv.Itoa(i) != k || i < 0 || i >= len(x) {
			return nil, ErrPath
		}
		y := slices.Clone(x)
		if len(a) == 1 && value == nil {
			return slices.Delete(y, i, i+1), nil
		}
		y[i], e = setPointer(x[i], a[1:], value)
		return y, e
	}
	return nil, ErrPath
}

func Resolve(data map[string]any, path string) any { v, _ := lookup(data, path); return v }

// SetData applies an A2UI data model update without mutating the prior model.
// The root is an object, and a null value removes the addressed member.
func SetData(data map[string]any, path string, value any) (map[string]any, error) {
	if err := checkDepth(value, 0); err != nil {
		return nil, err
	}
	parts, err := tokens(path)
	if err != nil {
		return nil, err
	}
	next, err := setPointer(data, parts, value)
	if err != nil {
		return nil, err
	}
	if next == nil {
		return map[string]any{}, nil
	}
	model, ok := next.(map[string]any)
	if !ok {
		return nil, ErrPath
	}
	return model, nil
}
