// Package answer validates the final output of a text-only graph.
package answer

import (
	"strings"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/message"
)

// Text preserves all text bytes, including surrounding whitespace. A pending
// tool call, preview or non-text attachment cannot finish a text-only task.
func Text(msg message.Message) (string, bool) {
	ai, ok := msg.(*message.AIMessage)
	if !ok || ai == nil || len(ai.ToolCalls) != 0 {
		return "", false
	}
	for _, part := range ai.Parts() {
		switch p := part.(type) {
		case message.TextPart:
		case *message.TextPart:
			if p == nil {
				return "", false
			}
		default:
			return "", false
		}
	}
	text := ai.String()
	if strings.TrimSpace(text) == "" || !utf8.ValidString(text) {
		return "", false
	}
	return text, true
}
