package protocol

import (
	"strings"
	"unicode"
)

const UseCommand = "/use"

func FileReference(id string) string { return "[file:" + id + "]" }

// ChatText places explicit command and skill selections before the quoted
// span. It returns false for conflicting directives.
func ChatText(command string, skills []string, quote, body string) (string, bool) {
	if len(skills) > 0 {
		if command != "" && command != UseCommand {
			return "", false
		}
		command = UseCommand + " " + strings.Join(skills, ",")
	}
	if command == "" {
		return Quote(quote, body), true
	}
	return strings.TrimSpace(command + " " + Quote(quote, strings.TrimLeftFunc(body, unicode.IsSpace))), true
}

// Quote uses standard Markdown to preserve the quoted span
// in session history and in clients without a native quote preview.
func Quote(quote, body string) string {
	if quote == "" {
		return body
	}
	quote = strings.ReplaceAll(quote, "\r\n", "\n")
	return "> " + strings.ReplaceAll(quote, "\n", "\n> ") + "\n\n" + body
}

func SplitQuote(text string) (string, string) {
	if strings.HasPrefix(text, "> ") {
		block, body, ok := strings.Cut(text, "\n\n")
		if ok {
			lines := strings.Split(block, "\n")
			for i, line := range lines {
				if !strings.HasPrefix(line, "> ") {
					return "", text
				}
				lines[i] = line[2:]
			}
			return strings.Join(lines, "\n"), body
		}
	}
	return "", text
}
