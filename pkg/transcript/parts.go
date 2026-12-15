package transcript

import (
	"strconv"
	"strings"
)

const MessageSplitMarker = "<|[SPLIT]|>"

// SegmentID leaves the original ID on the first row so a stream can start
// before the model has decided whether to include a marker.
func SegmentID(id string, index int) string {
	if index == 0 {
		return id
	}
	return PartID(id, "part:"+strconv.Itoa(index))
}

func SplitByMarker(content string) []string {
	if content == "" {
		return nil
	}
	if !strings.Contains(content, MessageSplitMarker) {
		return []string{content}
	}
	var parts []string
	for part := range strings.SplitSeq(content, MessageSplitMarker) {
		if text := strings.TrimSpace(part); text != "" {
			parts = append(parts, text)
		}
	}
	if len(parts) == 0 {
		return []string{content}
	}
	return parts
}
