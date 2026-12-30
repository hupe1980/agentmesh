// Package content provides common conversions for text-only model adapters.
package content

import (
	"fmt"
	"strings"

	"github.com/hupe1980/agentmesh/message"
)

// Text joins text parts and rejects content the adapter cannot transmit.
func Text(msg message.Message) (string, error) {
	var text strings.Builder
	for _, part := range msg.Parts() {
		switch p := part.(type) {
		case message.TextPart:
			text.WriteString(p.Text)
		case *message.TextPart:
			if p == nil {
				return "", fmt.Errorf("nil text part")
			}
			text.WriteString(p.Text)
		default:
			return "", fmt.Errorf("unsupported message part %T", part)
		}
	}
	return text.String(), nil
}
