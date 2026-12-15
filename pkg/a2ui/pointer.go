package a2ui

import (
	"maps"
	"slices"
	"strconv"
	"strings"
)

// ResolvePath resolves a JSON Pointer path against an optional template scope.
// Absolute paths (starting with "/") are returned unchanged (normalized);
// relative paths (not starting with "/") are joined onto scope.
func ResolvePath(scope, path string) string {
	path = strings.TrimSpace(path)
	if path == "" || path == "." {
		if scope == "" {
			return "/"
		}
		return normalizePointer(scope)
	}
	if strings.HasPrefix(path, "/") {
		return normalizePointer(path)
	}
	base := normalizePointer(scope)
	if base == "/" {
		return "/" + path
	}
	return base + "/" + path
}

func normalizePointer(p string) string {
	p = strings.TrimRight(strings.TrimSpace(p), "/")
	if strings.HasPrefix(p, "/") {
		return p
	}
	return "/" + p
}

func pointerTokens(path string) []string {
	p := normalizePointer(path)
	if p == "/" {
		return nil
	}
	parts := strings.Split(p[1:], "/")
	for i, part := range parts {
		part = strings.ReplaceAll(part, "~1", "/")
		part = strings.ReplaceAll(part, "~0", "~")
		parts[i] = part
	}
	return parts
}

func escapePointerToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	token = strings.ReplaceAll(token, "/", "~1")
	return token
}

// JoinPointer appends a single unescaped segment onto a JSON Pointer path.
func JoinPointer(base, segment string) string {
	b := normalizePointer(base)
	seg := escapePointerToken(segment)
	if b == "/" {
		return "/" + seg
	}
	return b + "/" + seg
}

// GetPointer reads the value at RFC 6901 path from root.
func GetPointer(root any, path string) (any, bool) {
	if checkPointer(path) != nil {
		return nil, false
	}
	tokens := pointerTokens(path)
	cur := root
	for _, tok := range tokens {
		switch node := cur.(type) {
		case map[string]any:
			next, ok := node[tok]
			if !ok {
				return nil, false
			}
			cur = next
		case []any:
			idx, err := strconv.Atoi(tok)
			if err != nil || idx < 0 || idx >= len(node) {
				return nil, false
			}
			cur = node[idx]
		default:
			return nil, false
		}
	}
	return cur, true
}

// SetPointer copies the modified path. Invalid or oversized writes leave the
// previous value intact. Protocol handlers use setPointer to report the error.
func SetPointer(root any, path string, val any) any {
	next, err := setPointer(root, path, val)
	if err != nil {
		return root
	}
	return next
}

func setPointer(root any, path string, val any) (any, error) {
	if err := checkPointer(path); err != nil {
		return nil, err
	}
	tokens := pointerTokens(path)
	if err := checkValue(val, len(tokens)); err != nil {
		return nil, err
	}
	next, err := setPointerTokens(root, tokens, val)
	if err != nil {
		return nil, err
	}
	if err := checkSize("data model", next, MaxDataBytes); err != nil {
		return nil, err
	}
	return next, nil
}

func setPointerTokens(node any, tokens []string, val any) (any, error) {
	if len(tokens) == 0 {
		return deepClone(val), nil
	}
	tok := tokens[0]
	if arr, ok := node.([]any); ok {
		idx, err := strconv.Atoi(tok)
		if err != nil || idx < 0 || idx >= MaxArrayLength {
			return nil, errArrayIndex
		}
		resized := make([]any, max(len(arr), idx+1))
		copy(resized, arr)
		resized[idx], err = setPointerTokens(resized[idx], tokens[1:], val)
		return resized, err
	}
	current, _ := node.(map[string]any)
	if _, exists := current[tok]; !exists && len(current) >= MaxArrayLength {
		return nil, LimitError("object fields", len(current)+1, MaxArrayLength)
	}
	child, err := setPointerTokens(current[tok], tokens[1:], val)
	if err != nil {
		return nil, err
	}
	next := maps.Clone(current)
	if next == nil {
		next = make(map[string]any)
	}
	next[tok] = child
	return next, nil
}

// DeletePointer removes the key or array element at RFC 6901 path and returns
// the updated root.
func DeletePointer(root any, path string) any {
	if checkPointer(path) != nil {
		return root
	}
	tokens := pointerTokens(path)
	if len(tokens) == 0 {
		return map[string]any{}
	}
	return deletePointerTokens(root, tokens)
}

func deletePointerTokens(node any, tokens []string) any {
	tok := tokens[0]
	last := len(tokens) == 1
	switch cur := node.(type) {
	case map[string]any:
		cur = maps.Clone(cur)
		if last {
			delete(cur, tok)
			return cur
		}
		if child, ok := cur[tok]; ok {
			cur[tok] = deletePointerTokens(child, tokens[1:])
		}
		return cur
	case []any:
		idx, err := strconv.Atoi(tok)
		if err != nil || idx < 0 || idx >= len(cur) {
			return cur
		}
		cur = slices.Clone(cur)
		if last {
			return slices.Delete(cur, idx, idx+1)
		}
		cur[idx] = deletePointerTokens(cur[idx], tokens[1:])
		return cur
	default:
		return node
	}
}
