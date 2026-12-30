package middleware

import (
	"context"
	"errors"
	"iter"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/stretchr/testify/require"
)

func schemaRequest(t *testing.T, retries int) *model.Request {
	t.Helper()
	output, err := schema.NewOutputSchema("example", struct {
		Name string `json:"name" jsonschema:"required"`
	}{}, schema.WithValidationPolicy(schema.ValidationWithRetry(retries)))
	require.NoError(t, err)
	messages := make([]message.Message, 1, 6)
	messages[0] = message.NewHumanMessageFromText("test")
	return &model.Request{Messages: messages, OutputSchema: &output, Instructions: "policy", Stream: true}
}

func withRetries(exec model.Executor, schemaFirst bool) model.Executor {
	transport := NewRetryMiddleware(WithInitialBackoff(0), WithMaxRetries(1))
	validation := NewSchemaValidationMiddleware()
	if schemaFirst {
		return model.Chain(exec, validation, transport)
	}
	return model.Chain(exec, transport, validation)
}

func TestVisibleSchemaFailure(t *testing.T) {
	for _, order := range []string{"schema-first", "transport-first"} {
		t.Run(order, func(t *testing.T) {
			attempts := 0
			exec := model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					attempts++
					if attempts > 1 {
						yield(&model.Response{Message: message.NewAIMessageFromText(`{"name":"replacement"}`)}, nil)
						return
					}
					for _, part := range []string{"first", "second"} {
						if !yield(&model.Response{Message: message.NewAIMessageFromText(part), Partial: true}, nil) {
							return
						}
					}
					yield(&model.Response{Message: message.NewAIMessageFromText(`{"bad":"private-marker"}`)}, nil)
				}
			})
			responses, errs := collect(t.Context(), withRetries(exec, order == "schema-first"), schemaRequest(t, 1))
			require.Equal(t, 1, attempts)
			require.Len(t, responses, 2)
			require.True(t, responses[0].Partial && responses[1].Partial)
			require.Equal(t, "first", responses[0].Message.String())
			require.Equal(t, "second", responses[1].Message.String())
			require.Len(t, errs, 1)
			var validation *SchemaValidationError
			require.ErrorAs(t, errs[0], &validation)
			require.Equal(t, 1, validation.Attempts)
			require.NotContains(t, errs[0].Error(), "private-marker")
		})
	}
}

func TestStreamingAdvisoryPolicy(t *testing.T) {
	for _, action := range []schema.FailureAction{schema.WarnOnError, schema.IgnoreOnError} {
		for _, mode := range []string{"preview", "final-only"} {
			t.Run(string(action)+"/"+mode, func(t *testing.T) {
				req := schemaRequest(t, 0)
				req.OutputSchema.Validation.OnFailure = action
				req.Stream = mode == "final-only"
				// A provider may produce a preview despite a nonstreaming request.
				exec := model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
					return func(yield func(*model.Response, error) bool) {
						if mode == "preview" && !yield(&model.Response{Partial: true, Message: message.NewAIMessageFromText("{")}, nil) {
							return
						}
						yield(&model.Response{Message: message.NewAIMessageFromText("{}")}, nil)
					}
				})
				out, errs := collect(t.Context(), withRetries(exec, false), req)
				for _, resp := range out {
					require.True(t, resp.Partial)
				}
				require.Len(t, errs, 1)
				var validation *SchemaValidationError
				require.ErrorAs(t, errs[0], &validation)
			})
		}
	}
}

type unavailableValidator struct{ cause error }

func (v unavailableValidator) Validate(context.Context, map[string]any, string) (*schema.ValidationResult, error) {
	return nil, v.cause
}

func TestValidatorFailureIsTerminal(t *testing.T) {
	cause := errors.New("validation failed on private-marker")
	req := schemaRequest(t, 1)
	req.OutputSchema.Validation.Validator = unavailableValidator{cause}
	calls := 0
	exec := model.WrapFunc(func(ctx context.Context, req *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			calls++
			yield(&model.Response{Message: message.NewAIMessageFromText("{}")}, nil)
		}
	})
	out, errs := collect(t.Context(), withRetries(exec, false), req)
	require.Equal(t, 1, calls)
	require.Empty(t, out)
	require.Len(t, errs, 1)
	require.ErrorIs(t, errs[0], cause)
	require.NotContains(t, errs[0].Error(), "private-marker")
}

func TestHiddenValidationRetries(t *testing.T) {
	for _, order := range []string{"schema-first", "transport-first"} {
		for _, trial := range []struct {
			name              string
			retries, attempts int
			succeed           bool
		}{
			{"zero", 0, 1, false},
			{"exhausted", 1, 2, false},
			{"corrected", 1, 2, true},
			{"negative", -1, 1, false},
		} {
			t.Run(order+"/"+trial.name, func(t *testing.T) {
				req := schemaRequest(t, trial.retries)
				req.Stream = false
				calls := 0
				exec := model.WrapFunc(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
					return func(yield func(*model.Response, error) bool) {
						calls++
						if calls == 2 {
							require.Len(t, r.Messages, 3)
							require.Equal(t, "policy", r.Instructions)
							require.Equal(t, message.TypeAI, r.Messages[1].Type())
							require.Contains(t, r.Messages[1].String(), "marker")
							require.Equal(t, message.TypeHuman, r.Messages[2].Type())
							require.NotContains(t, r.Messages[2].String(), "marker")
						}
						text := `{"invalid":"marker"}`
						if trial.succeed && calls == trial.attempts {
							text = `{"name":"ok"}`
						}
						yield(&model.Response{Message: message.NewAIMessageFromText(text)}, nil)
					}
				})
				responses, errs := collect(t.Context(), withRetries(exec, order == "schema-first"), req)
				require.Equal(t, trial.attempts, calls)
				require.Len(t, req.Messages, 1)
				require.Nil(t, req.Messages[:2][1])
				if trial.succeed {
					require.Empty(t, errs)
					require.Len(t, responses, 1)
					require.JSONEq(t, `{"name":"ok"}`, responses[0].Message.String())
				} else {
					require.Empty(t, responses)
					require.Len(t, errs, 1)
					var validation *SchemaValidationError
					require.ErrorAs(t, errs[0], &validation)
					require.Equal(t, trial.attempts, validation.Attempts)
				}
			})
		}
	}
}

func TestStreamStopsCooperatively(t *testing.T) {
	for _, order := range []string{"schema-first", "transport-first"} {
		t.Run(order, func(t *testing.T) {
			calls := 0
			stopped := make(chan struct{})
			exec := model.WrapFunc(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					calls++
					if yield(&model.Response{Partial: true, Message: message.NewAIMessageFromText("visible")}, nil) {
						t.Error("producer was asked for another response")
					}
					select {
					case <-ctx.Done():
					case <-time.After(100 * time.Millisecond):
						t.Error("producer context not canceled on stop")
					}
					close(stopped)
				}
			})
			for range withRetries(exec, order == "schema-first").Generate(t.Context(), schemaRequest(t, 1)) {
				break
			}
			select {
			case <-stopped:
			default:
				t.Fatal("producer not joined")
			}
			require.Equal(t, 1, calls)
		})
	}
}

func TestStreamWithoutFinal(t *testing.T) {
	for _, order := range []string{"schema-first", "transport-first"} {
		t.Run(order, func(t *testing.T) {
			exec := model.WrapFunc(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					yield(&model.Response{Partial: true, Message: message.NewAIMessageFromText("visible")}, nil)
				}
			})
			out, errs := collect(t.Context(), withRetries(exec, order == "schema-first"), schemaRequest(t, 1))
			require.Len(t, out, 1)
			require.Len(t, errs, 1)
			require.ErrorIs(t, errs[0], model.ErrNoResponse)
		})
	}
}

func TestRetryTransportBudget(t *testing.T) {
	fail := errors.New("connection failed")
	attempts := 0
	exec := model.WrapFunc(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
		return func(yield func(*model.Response, error) bool) {
			attempts++
			switch attempts {
			case 1, 3:
				yield(nil, fail)
			case 2:
				yield(&model.Response{Message: message.NewAIMessageFromText("{}")}, nil)
			case 4:
				yield(&model.Response{Message: message.NewAIMessageFromText(`{"name":"ok"}`)}, nil)
			}
		}
	})
	out, errs := collect(t.Context(), withRetries(exec, true), schemaRequest(t, 1))
	require.Len(t, out, 1)
	require.Empty(t, errs)
	require.Equal(t, 4, attempts)
}

func TestTerminalRetry(t *testing.T) {
	for _, order := range []bool{false, true} {
		for _, terminal := range []bool{false, true} {
			calls := 0
			next := model.WrapFunc(func(context.Context, *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					calls++
					if calls == 1 {
						if terminal {
							yield(nil, &model.IncompleteResponseError{Kind: model.IncompleteLimit})
						} else {
							yield(nil, errors.New("temporary"))
						}
						return
					}
					yield(&model.Response{Message: message.NewAIMessageFromText(`{"name":"ok"}`)}, nil)
				}
			})
			_, err := model.Last(withRetries(next, order).Generate(t.Context(), schemaRequest(t, 3)))
			if terminal {
				require.ErrorIs(t, err, model.ErrNoResponse)
				require.Equal(t, 1, calls)
			} else {
				require.NoError(t, err)
				require.Equal(t, 2, calls)
			}
		}
	}
}
