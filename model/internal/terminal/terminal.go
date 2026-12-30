// Package terminal translates rejected provider endings to bounded errors.
package terminal

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
)

// Reject classifies a rejected ending. Adapters decide which endings are valid.
func Reject(reason string) error {
	var kind model.IncompleteKind
	switch reason {
	case "length", "max_tokens", "model_context_window_exceeded", "MAX_TOKENS":
		kind = model.IncompleteLimit
	case "content_filter", "content_filtered", "refusal", "guardrail_intervened", "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY", "IMAGE_PROHIBITED_CONTENT":
		kind = model.IncompleteFiltered
	case "", "stop", "tool_calls", "tool_use", "STOP", "end_turn", "stop_sequence", "pause_turn", "MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL":
		kind = model.IncompletePartial
	default:
		kind = model.IncompleteUnsupported
	}
	return &model.IncompleteResponseError{Kind: kind}
}

// Converse validates the text and tool endings shared by Anthropic and Bedrock.
func Converse(reason string, tools bool) error {
	if tools && reason == "tool_use" || !tools && (reason == "end_turn" || reason == "stop_sequence") {
		return nil
	}
	return Reject(reason)
}

// StreamError preserves cancellation and pre-output transport failures.
// A truncated frame or failure after terminal evidence ends this invocation.
func StreamError(err error, ended bool) error {
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var malformed *json.SyntaxError
	if ended || errors.Is(err, io.ErrUnexpectedEOF) || errors.As(err, &malformed) {
		return Reject("")
	}
	return err
}

// ValidCall checks that the provider returned a complete function invocation.
// The executor checks registration, schema and policy separately.
func ValidCall(c message.ToolCall) bool {
	args := strings.TrimSpace(c.Arguments)
	return c.Name != "" && strings.HasPrefix(args, "{") && json.Valid([]byte(args))
}
