package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/tool"
)

const defaultResultLimit = 64 << 10

// ToolResultError means an executed group could not be published to the
// model. The external effects may have succeeded. Index is zero-based.
type ToolResultError struct {
	Index int
	Kind  string // encoding, too_large or changed
	Limit int    // aggregate byte limit
}

func (e *ToolResultError) Error() string {
	return fmt.Sprintf("agent: tool result %d rejected (%s, group limit %d bytes)", e.Index, e.Kind, e.Limit)
}

// Only explicit serialization defines the model-facing value. A user
// marshaler may panic or include private content in the error it returns.
func publicBody(v any) (body string, ok bool) {
	if text, plain := v.(string); plain {
		return text, utf8.ValidString(text)
	}
	defer func() {
		if recover() != nil {
			body, ok = "", false
		}
	}()
	encoded, err := json.Marshal(v)
	if err != nil || !utf8.Valid(encoded) {
		return "", false
	}
	return string(encoded), true
}

func projectResults(ctx context.Context, results []tool.ExecutionResult, limit int) error {
	remaining := limit
	for i, r := range results {
		if err := ctx.Err(); err != nil {
			return err
		}
		body := "Tool failed."
		if r.Error == nil {
			var ok bool
			body, ok = publicBody(r.Result)
			if !ok {
				return &ToolResultError{i, "encoding", limit}
			}
		}
		if len(body) > remaining {
			return &ToolResultError{i, "too_large", limit}
		}
		remaining -= len(body)
		results[i].Result = body
	}
	return ctx.Err()
}

func prepareResults(ctx context.Context, calls []tool.Call, receipts []tool.ExecutionResult, err error, reviewed bool, limit int) ([]tool.ExecutionResult, error) {
	if err == nil {
		err = validateReceipts(ctx, calls, receipts, reviewed)
	}
	// The executor may retain its own typed receipt slice.
	projected := slices.Clone(receipts)
	if err == nil {
		err = projectResults(ctx, projected, limit)
	}
	if err != nil {
		for i := range projected {
			projected[i].Result = nil
		}
	}
	return projected, err
}
