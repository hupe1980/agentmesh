package middleware

import (
	"context"
	"fmt"
	"iter"
	"slices"

	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/schema"
)

// SchemaValidationError reports a rejected final answer or a validator error.
// The summary omits user data. Treat the details and wrapped error as private.
type SchemaValidationError struct {
	// Errors contains the validation errors from the last attempt.
	Errors []schema.ValidationError

	// Attempts is the total number of attempts made.
	Attempts int

	cause error
}

// Unwrap exposes failures of the validator itself.
func (e *SchemaValidationError) Unwrap() error { return e.cause }

// Error implements the error interface.
func (e *SchemaValidationError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("schema validator failed after %d attempt(s)", e.Attempts)
	}
	return fmt.Sprintf("schema validation failed after %d attempt(s): %d error(s)", e.Attempts, len(e.Errors))
}

// SchemaValidationMiddleware validates model output against the request's OutputSchema.
// It reads the ValidationPolicy from OutputSchema to determine retry behavior and failure handling.
type SchemaValidationMiddleware struct{}

// NewSchemaValidationMiddleware creates a new schema validation middleware.
func NewSchemaValidationMiddleware() *SchemaValidationMiddleware {
	return &SchemaValidationMiddleware{}
}

// Wrap validates only complete answers. Once a preview escapes, a failed
// validation ends the stream, even under a warning or ignore policy.
func (m *SchemaValidationMiddleware) Wrap(next model.Executor) model.Executor {
	return model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			if req == nil || req.OutputSchema == nil || req.OutputSchema.Validation == nil || !req.OutputSchema.Validation.Enabled {
				a := runAttempt(ctx, next, req, yield)
				if a.err != nil {
					yield(nil, a.err)
				} else if a.final != nil {
					yield(a.final, nil)
				}
				return
			}
			validateAnswer(ctx, next, req, yield)
		}
	})
}

func validateAnswer(ctx context.Context, next model.Executor, req *model.Request, yield func(*model.Response, error) bool) {
	policy := req.OutputSchema.Validation
	validator := policy.Validator
	if validator == nil {
		validator = schema.NewValidator()
	}
	current := req
	for retries := 0; ; retries++ {
		a := runAttempt(ctx, next, current, yield)
		if a.err != nil {
			yield(nil, a.err)
			return
		}
		if a.final == nil {
			return
		}
		if message.HasToolCalls(a.final.Message) {
			// Tool validation is a separate operation before dispatch.
			yield(a.final, nil)
			return
		}
		result, err := validator.Validate(ctx, req.OutputSchema.Schema, a.final.Message.String())
		if err := ctx.Err(); err != nil {
			yield(nil, err)
			return
		}
		if err != nil {
			yield(nil, &SchemaValidationError{Attempts: retries + 1, cause: err})
			return
		}
		if result == nil {
			yield(nil, &SchemaValidationError{Attempts: retries + 1, cause: fmt.Errorf("schema validator returned no result")})
			return
		}
		if result.Valid {
			yield(a.final, nil)
			return
		}
		if !a.visible && retries < policy.MaxRetries {
			current = withFeedback(req, a.final.Message)
			continue
		}
		failure := &SchemaValidationError{Errors: result.Errors, Attempts: retries + 1}
		if !a.visible && !req.Stream && advisory(ctx, policy.OnFailure, failure) {
			yield(a.final, nil)
			return
		}
		yield(nil, failure)
		return
	}
}

func advisory(ctx context.Context, action schema.FailureAction, failure *SchemaValidationError) bool {
	switch action {
	case schema.WarnOnError:
		logging.FromContext(ctx).Warn("schema validation failed", "errors", len(failure.Errors), "attempts", failure.Attempts)
		return true
	case schema.IgnoreOnError:
		return true
	default:
		return false
	}
}

// Include only the previous answer. Keep rejected text in the assistant role
// and use a fixed correction request so the model cannot write instructions.
func withFeedback(original *model.Request, answer message.Message) *model.Request {
	req := *original
	req.Messages = append(slices.Clip(original.Messages), answer,
		message.NewHumanMessageFromText("The previous answer failed validation. Return corrected JSON matching the requested schema."))
	return &req
}
