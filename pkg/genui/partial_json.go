package genui

import (
	"encoding/json"
	"strings"
)

// ParsePartialObject repairs a truncated JSON object prefix (such as streamed
// tool call arguments) and decodes the valid prefix into a Go map.
//
// Strings in value positions are closed so streamed text fields grow smoothly;
// incomplete object keys, trailing colons/commas, truncated escapes (including
// partial \uXXXX sequences), and incomplete literals/numbers are trimmed cleanly.
func ParsePartialObject(raw string) (map[string]any, bool) {
	if len(raw) > MaxBatchBytes {
		return nil, false
	}
	repaired, ok := repairPartialJSONObject(raw)
	if !ok {
		return nil, false
	}
	var out map[string]any
	if err := json.Unmarshal([]byte(repaired), &out); err != nil || out == nil {
		return nil, false
	}
	return out, true
}

type jsonContainer struct {
	kind byte // '{' or '['
	// safeLen is the length in out representing the last complete state of this
	// container (right after '{'/'[' or right after a completed element/pair,
	// before any trailing comma or in-progress key/value).
	safeLen int
	// state tracks the grammar position inside this container:
	// For '{':
	//   0 = expect key or '}'
	//   1 = after key, expect ':'
	//   2 = after ':', expect value
	//   3 = after value, expect ',' or '}'
	//   4 = after ',', expect key
	// For '[':
	//   0 = expect value or ']'
	//   3 = after value, expect ',' or ']'
	//   4 = after ',', expect value
	state int
}

func repairPartialJSONObject(raw string) (string, bool) {
	i := skipWS(raw, 0)
	if i >= len(raw) || raw[i] != '{' {
		return "", false
	}

	var out strings.Builder
	out.Grow(len(raw) + 16)
	var stack []jsonContainer

	push := func(kind byte) {
		out.WriteByte(kind)
		stack = append(stack, jsonContainer{
			kind:    kind,
			safeLen: out.Len(),
			state:   0,
		})
	}

	completeValue := func() {
		if len(stack) == 0 {
			return
		}
		top := &stack[len(stack)-1]
		top.state = 3
		top.safeLen = out.Len()
	}

	rollbackToSafe := func() {
		if len(stack) == 0 {
			return
		}
		// If the top container is in the middle of an incomplete object key or
		// missing value, revert out to its last complete point.
		top := &stack[len(stack)-1]
		if out.Len() > top.safeLen {
			s := out.String()[:top.safeLen]
			out.Reset()
			out.WriteString(s)
		}
	}

	push('{')
	i++

	for i < len(raw) && len(stack) > 0 {
		i = skipWS(raw, i)
		if i >= len(raw) {
			break
		}
		top := &stack[len(stack)-1]
		ch := raw[i]

		if top.kind == '{' {
			switch top.state {
			case 0, 4:
				if ch == '}' && top.state == 0 {
					out.WriteByte('}')
					stack = stack[:len(stack)-1]
					completeValue()
					i++
					continue
				}
				if ch != '"' {
					rollbackToSafe()
					goto finish
				}
				end, closed := scanJSONString(raw, i)
				if !closed {
					// Incomplete key at end of stream: discard key.
					rollbackToSafe()
					goto finish
				}
				out.WriteString(raw[i:end])
				top.state = 1
				i = end
			case 1:
				if ch != ':' {
					rollbackToSafe()
					goto finish
				}
				out.WriteByte(':')
				top.state = 2
				i++
			case 2:
				next, done := scanJSONValue(raw, i, &out, &stack, push, completeValue, rollbackToSafe)
				i = next
				if done {
					goto finish
				}
			case 3:
				switch ch {
				case ',':
					out.WriteByte(',')
					top.state = 4
					i++
				case '}':
					out.WriteByte('}')
					stack = stack[:len(stack)-1]
					completeValue()
					i++
				default:
					rollbackToSafe()
					goto finish
				}
			}
		} else {
			// Array '['
			switch top.state {
			case 0, 4:
				if ch == ']' && top.state == 0 {
					out.WriteByte(']')
					stack = stack[:len(stack)-1]
					completeValue()
					i++
					continue
				}
				next, done := scanJSONValue(raw, i, &out, &stack, push, completeValue, rollbackToSafe)
				i = next
				if done {
					goto finish
				}
			case 3:
				switch ch {
				case ',':
					out.WriteByte(',')
					top.state = 4
					i++
				case ']':
					out.WriteByte(']')
					stack = stack[:len(stack)-1]
					completeValue()
					i++
				default:
					rollbackToSafe()
					goto finish
				}
			}
		}
	}

finish:
	if len(stack) > 0 {
		// Trim any dangling key, colon, or trailing comma in the innermost open container.
		top := &stack[len(stack)-1]
		if top.state == 1 || top.state == 2 || top.state == 4 {
			rollbackToSafe()
		}
		for k := len(stack) - 1; k >= 0; k-- {
			if stack[k].kind == '{' {
				out.WriteByte('}')
			} else {
				out.WriteByte(']')
			}
		}
	}
	res := out.String()
	if res == "" {
		return "", false
	}
	return res, true
}

func scanJSONValue(
	raw string,
	i int,
	out *strings.Builder,
	stack *[]jsonContainer,
	push func(byte),
	completeValue func(),
	rollbackToSafe func(),
) (int, bool) {
	ch := raw[i]
	switch ch {
	case '{', '[':
		if len(*stack) >= maxValueDepth {
			rollbackToSafe()
			return len(raw), true
		}
		push(ch)
		return i + 1, false
	case '"':
		end, closed := scanJSONString(raw, i)
		if closed {
			out.WriteString(raw[i:end])
			completeValue()
			return end, false
		}
		// Keep streamed string content by trimming any incomplete escape at the tail.
		trimmed := trimIncompleteEscape(raw[i:end])
		out.WriteString(trimmed)
		out.WriteByte('"')
		completeValue()
		return len(raw), true
	default:
		end := scanJSONAtom(raw, i)
		atom := raw[i:end]
		if end == len(raw) && !isCompleteJSONAtom(atom) {
			rollbackToSafe()
			return len(raw), true
		}
		if !isCompleteJSONAtom(atom) {
			rollbackToSafe()
			return len(raw), true
		}
		out.WriteString(atom)
		completeValue()
		return end, false
	}
}

func skipWS(s string, i int) int {
	for i < len(s) {
		switch s[i] {
		case ' ', '\t', '\r', '\n':
			i++
		default:
			return i
		}
	}
	return i
}

// scanJSONString starts at raw[i] == '"' and returns (nextIndex, closed).
func scanJSONString(raw string, i int) (int, bool) {
	i++ // skip opening '"'
	escaped := false
	for i < len(raw) {
		ch := raw[i]
		if escaped {
			escaped = false
			i++
			continue
		}
		if ch == '\\' {
			escaped = true
			i++
			continue
		}
		if ch == '"' {
			return i + 1, true
		}
		i++
	}
	return len(raw), false
}

// trimIncompleteEscape removes a dangling backslash or partial \uXXXX escape
// from an unclosed JSON string prefix (which begins with '"').
func trimIncompleteEscape(s string) string {
	// Walk from the opening quote so we know exact escape boundaries.
	lastSafe := 1
	i := 1
	for i < len(s) {
		if s[i] != '\\' {
			// Also avoid slicing through a trailing multi-byte UTF-8 rune,
			// though Go strings from valid SSE/UTF-8 deltas are rune-aligned.
			i++
			lastSafe = i
			continue
		}
		if i+1 >= len(s) {
			return s[:lastSafe]
		}
		next := s[i+1]
		if next == 'u' {
			if i+6 > len(s) {
				return s[:lastSafe]
			}
			for j := i + 2; j < i+6; j++ {
				if !isHexDigit(s[j]) {
					return s[:lastSafe]
				}
			}
			i += 6
			lastSafe = i
			continue
		}
		i += 2
		lastSafe = i
	}
	return s[:lastSafe]
}

func isHexDigit(b byte) bool {
	return b >= '0' && b <= '9' || b >= 'a' && b <= 'f' || b >= 'A' && b <= 'F'
}

func scanJSONAtom(raw string, i int) int {
	for i < len(raw) {
		switch raw[i] {
		case ' ', '\t', '\r', '\n', ',', ']', '}':
			return i
		default:
			i++
		}
	}
	return i
}

func isCompleteJSONAtom(atom string) bool {
	if atom == "" {
		return false
	}
	switch atom {
	case "true", "false", "null":
		return true
	}
	return isValidJSONNumber(atom)
}

func isValidJSONNumber(s string) bool {
	i := 0
	if i < len(s) && s[i] == '-' {
		i++
	}
	if i >= len(s) {
		return false
	}
	if s[i] == '0' {
		i++
	} else if s[i] >= '1' && s[i] <= '9' {
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
	} else {
		return false
	}
	if i < len(s) && s[i] == '.' {
		i++
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	if i < len(s) && (s[i] == 'e' || s[i] == 'E') {
		i++
		if i < len(s) && (s[i] == '+' || s[i] == '-') {
			i++
		}
		start := i
		for i < len(s) && s[i] >= '0' && s[i] <= '9' {
			i++
		}
		if i == start {
			return false
		}
	}
	return i == len(s)
}
