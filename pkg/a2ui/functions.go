package a2ui

import (
	"encoding/json"
	"fmt"
	"math"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// EvalFunction evaluates an A2UI Basic Catalog function call against s at scope.
func (s *Surface) EvalFunction(fc *FunctionCall, scope string) any {
	eval := evaluation{surface: s, remaining: MaxRenderNodes}
	return eval.call(fc, scope, 0)
}

// Bound nested evaluations, including expressions reached through data bindings.
type evaluation struct {
	surface   *Surface
	remaining int
}

func (e *evaluation) call(fc *FunctionCall, scope string, depth int) any {
	if fc == nil || e.surface == nil || depth >= MaxRenderDepth {
		return nil
	}
	if fc.Call == "@index" {
		index, ok := e.surface.scopeIndex(scope)
		if !ok {
			return nil
		}
		offset, _ := toFloat64(e.resolve(fc.Args["offset"], scope, depth+1))
		return float64(index) + offset
	}
	id := fc.CatalogID
	if id == "" {
		id = e.surface.CatalogID
	}
	if !knownCatalog(id) {
		return nil
	}
	switch fc.Call {
	case "required", "regex", "length", "numeric", "email":
		return map[string]any{"valid": e.basic(fc, scope, depth)}
	}
	return e.basic(fc, scope, depth)
}

func (e *evaluation) basic(fc *FunctionCall, scope string, depth int) any {
	args := fc.Args
	arg := func(name string) any {
		if args == nil {
			return nil
		}
		return e.resolve(args[name], scope, depth+1)
	}

	switch fc.Call {
	case "required":
		return evalRequired(arg("value"))
	case "regex":
		val := valueToString(arg("value"))
		pattern := valueToString(arg("pattern"))
		if pattern == "" {
			return true
		}
		if len([]rune(pattern)) > 256 || len([]rune(val)) > 4096 {
			return false
		}
		re, err := regexp.Compile(pattern)
		if err != nil {
			return false
		}
		return re.MatchString(val)
	case "length":
		val := []rune(valueToString(arg("value")))
		if minV, ok := toFloat64(arg("min")); ok && float64(len(val)) < minV {
			return false
		}
		if maxV, ok := toFloat64(arg("max")); ok && float64(len(val)) > maxV {
			return false
		}
		return true
	case "numeric":
		rawVal := arg("value")
		n, ok := toFloat64(rawVal)
		if !ok {
			if str, okStr := rawVal.(string); okStr {
				parsed, err := strconv.ParseFloat(strings.TrimSpace(str), 64)
				if err != nil {
					return false
				}
				n = parsed
			} else {
				return false
			}
		}
		if math.IsNaN(n) || math.IsInf(n, 0) {
			return false
		}
		if minV, ok := toFloat64(arg("min")); ok && !math.IsNaN(minV) && n < minV {
			return false
		}
		if maxV, ok := toFloat64(arg("max")); ok && !math.IsNaN(maxV) && n > maxV {
			return false
		}
		return true
	case "email":
		val := strings.TrimSpace(valueToString(arg("value")))
		if val == "" {
			return false
		}
		addr, err := mail.ParseAddress(val)
		return err == nil && addr.Address == val && strings.Contains(val, "@") &&
			strings.Contains(strings.Split(val, "@")[1], ".")
	case "and":
		items, ok := arg("values").([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			if !e.surface.valueToBool(e.resolve(item, scope, depth+1)) {
				return false
			}
		}
		return true
	case "or":
		items, ok := arg("values").([]any)
		if !ok {
			return false
		}
		for _, item := range items {
			if e.surface.valueToBool(e.resolve(item, scope, depth+1)) {
				return true
			}
		}
		return false
	case "not":
		return !e.surface.valueToBool(arg("value"))
	case "formatString":
		tpl := valueToString(arg("value"))
		return e.interpolate(tpl, scope, fc.CatalogID, depth+1)
	case "formatNumber":
		n, ok := toFloat64(arg("value"))
		if !ok {
			return valueToString(arg("value"))
		}
		decimals := -1
		if d, ok := toFloat64(arg("decimals")); ok && d >= 0 {
			decimals = int(min(d, 20))
		}
		grouping := true
		if g, ok := arg("grouping").(bool); ok {
			grouping = g
		}
		return formatNumberValue(n, decimals, grouping)
	case "formatCurrency":
		n, ok := toFloat64(arg("value"))
		if !ok {
			return valueToString(arg("value"))
		}
		currency := strings.ToUpper(strings.TrimSpace(valueToString(arg("currency"))))
		decimals := 2
		if d, ok := toFloat64(arg("decimals")); ok && d >= 0 {
			decimals = int(min(d, 20))
		}
		grouping := true
		if g, ok := arg("grouping").(bool); ok {
			grouping = g
		}
		numStr := formatNumberValue(n, decimals, grouping)
		if sym, ok := currencySymbols[currency]; ok {
			return sym + numStr
		}
		if currency == "" {
			return numStr
		}
		return currency + " " + numStr
	case "formatDate":
		rawVal := valueToString(arg("value"))
		pattern := valueToString(arg("format"))
		return formatDateValue(rawVal, pattern)
	case "pluralize":
		n, _ := toFloat64(arg("value"))
		switch {
		case n == 0 && args["zero"] != nil:
			return valueToString(arg("zero"))
		case n == 1 && args["one"] != nil:
			return valueToString(arg("one"))
		case n == 2 && args["two"] != nil:
			return valueToString(arg("two"))
		default:
			return valueToString(arg("other"))
		}
	case "openUrl":
		return valueToString(arg("url"))
	default:
		return nil
	}
}

func evalRequired(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case string:
		return strings.TrimSpace(x) != ""
	case []any:
		return len(x) > 0
	case []string:
		return len(x) > 0
	case map[string]any:
		return len(x) > 0
	case bool:
		return x
	default:
		return true
	}
}

var currencySymbols = map[string]string{
	"USD": "$",
	"EUR": "€",
	"GBP": "£",
	"JPY": "¥",
	"CNY": "¥",
	"KRW": "₩",
}

func formatNumberValue(n float64, decimals int, grouping bool) string {
	var raw string
	if decimals >= 0 {
		raw = strconv.FormatFloat(n, 'f', decimals, 64)
	} else {
		if math.Trunc(n) == n {
			raw = strconv.FormatFloat(n, 'f', 0, 64)
		} else {
			raw = strconv.FormatFloat(n, 'f', -1, 64)
		}
	}
	if !grouping {
		return raw
	}
	sign := ""
	if strings.HasPrefix(raw, "-") {
		sign = "-"
		raw = raw[1:]
	}
	intPart, fracPart, hasFrac := strings.Cut(raw, ".")
	if len(intPart) > 3 {
		var b strings.Builder
		rem := len(intPart) % 3
		if rem > 0 {
			b.WriteString(intPart[:rem])
		}
		for i := rem; i < len(intPart); i += 3 {
			if b.Len() > 0 {
				b.WriteByte(',')
			}
			b.WriteString(intPart[i : i+3])
		}
		intPart = b.String()
	}
	if hasFrac {
		return sign + intPart + "." + fracPart
	}
	return sign + intPart
}

func formatDateValue(raw, pattern string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	var parsed time.Time
	var err error
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05",
		"2006-01-02 15:04:05",
		"2006-01-02",
		"15:04:05",
		"15:04",
	} {
		parsed, err = time.Parse(layout, raw)
		if err == nil {
			break
		}
	}
	if err != nil {
		return raw
	}
	switch pattern {
	case "", "yyyy-MM-dd":
		return parsed.Format("2006-01-02")
	case "HH:mm":
		return parsed.Format("15:04")
	case "HH:mm:ss":
		return parsed.Format("15:04:05")
	case "yyyy-MM-dd HH:mm":
		return parsed.Format("2006-01-02 15:04")
	case "MMM d, yyyy":
		return parsed.Format("Jan 2, 2006")
	default:
		return formatDateWithUnicodePattern(parsed, pattern)
	}
}

var unicodeDateTokens = []struct{ token, goLayout string }{
	{"yyyy", "2006"},
	{"YYYY", "2006"},
	{"EEEE", "Monday"},
	{"EEE", "Mon"},
	{"EE", "Mon"},
	{"MMMM", "January"},
	{"MMM", "Jan"},
	{"MM", "01"},
	{"yy", "06"},
	{"dd", "02"},
	{"HH", "15"},
	{"hh", "03"},
	{"mm", "04"},
	{"ss", "05"},
	{"E", "Mon"},
	{"M", "1"},
	{"d", "2"},
	{"h", "3"},
	{"a", "PM"},
}

func formatDateWithUnicodePattern(parsed time.Time, pattern string) string {
	var out strings.Builder
	out.Grow(len(pattern) + 16)
	for i := 0; i < len(pattern); {
		if pattern[i] == '\'' {
			// Unicode CLDR single-quoted literal ('' escapes a single quote).
			i++
			if i < len(pattern) && pattern[i] == '\'' {
				out.WriteByte('\'')
				i++
				continue
			}
			for i < len(pattern) {
				if pattern[i] == '\'' {
					if i+1 < len(pattern) && pattern[i+1] == '\'' {
						out.WriteByte('\'')
						i += 2
						continue
					}
					i++
					break
				}
				out.WriteByte(pattern[i])
				i++
			}
			continue
		}
		matched := false
		for _, tok := range unicodeDateTokens {
			if strings.HasPrefix(pattern[i:], tok.token) {
				out.WriteString(parsed.Format(tok.goLayout))
				i += len(tok.token)
				matched = true
				break
			}
		}
		if !matched {
			out.WriteByte(pattern[i])
			i++
		}
	}
	return out.String()
}

func valueToString(v any) string {
	if v == nil {
		return ""
	}
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case map[string]any, []any, []string:
		b, _ := json.Marshal(x)
		return string(b)
	case bool:
		return strconv.FormatBool(x)
	default:
		return fmt.Sprint(x)
	}
}

func (s *Surface) valueToBool(v any) bool {
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(x, "true")
	case map[string]any:
		valid, _ := x["valid"].(bool)
		return valid
	default:
		f, ok := toFloat64(v)
		return ok && f != 0
	}
}
