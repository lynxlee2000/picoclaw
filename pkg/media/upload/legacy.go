package upload

import (
	"encoding/json"
	"strings"
)

type File struct {
	Filename string `json:"filename"`
	Type     string `json:"type"`
	Path     string `json:"path"`
}

// Legacy recognizes only the former Gateway-generated workspace
// footer. Unknown or ambiguous examples must survive history loading verbatim.
// Call only when the record predates the structured attachments field.
func Legacy(content string) (string, []File) {
	const opening, closing = "\n\n<uploaded_files>\n", "\n</uploaded_files>"
	body, ok := strings.CutSuffix(content, closing)
	if !ok {
		return content, nil
	}
	start := strings.LastIndex(body, opening)
	if start < 0 {
		return content, nil
	}
	var files []File
	raw := body[start+len(opening):]
	if json.Unmarshal([]byte(raw), &files) != nil || len(files) == 0 {
		return content, nil
	}
	for i := range files {
		file := &files[i]
		_, name, valid := Parts(file.Path)
		if !valid || name != file.Filename {
			return content, nil
		}
		if file.Type == "" {
			file.Type = "file"
		}
		if file.Type != "file" && file.Type != "image" {
			return content, nil
		}
	}
	return content[:start], files
}
