// Package audit checks model output before publication. Persisted snapshots
// continue to use structural validation only.
package audit

import (
	"regexp"
	"strings"
)

type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

type Finding struct {
	Code     string
	Severity Severity
	Message  string
	FixHint  string
}

func (f Finding) Error() string { return f.Code + ": " + f.Message + ". " + f.FixHint }

var todo = regexp.MustCompile(`(?i)(?:\b(?:TODO|FIXME)\s*:|(?://|/\*|<!--)\s*(?:TODO|FIXME)\b)`)

func placeholder() Finding {
	return Finding{"PLACEHOLDER", SeverityWarning, "Unfinished TODO", "Replace TODO with finished content."}
}
func AuditFallback(title, text string) []Finding {
	if strings.TrimSpace(title) != "" && strings.EqualFold(strings.TrimSpace(title), strings.TrimSpace(text)) {
		return []Finding{{"CARD_EMPTY_FALLBACK", SeverityWarning, "fallback_text repeats the title", "Summarize the key result in fallback_text."}}
	}
	return nil
}
