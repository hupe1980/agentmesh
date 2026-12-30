package agent_test

import (
	"context"
	"iter"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/middleware"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestNoDispatchAfterVisibleFailure(t *testing.T) {
	for _, order := range []string{"schema-first", "transport-first"} {
		t.Run(order, func(t *testing.T) {
			target := testutil.NewToolBuilder("send").WithResult("sent").Build()
			partial := message.NewAIMessageFromText("preview")
			partial.ToolCalls = []message.ToolCall{{Name: "send", ID: "one", Arguments: "{"}}
			attempts := 0
			mdl := testutil.NewModelBuilder().WithStructuredOutput(true).WithGenerator(func(ctx context.Context, r *model.Request) iter.Seq2[*model.Response, error] {
				return func(yield func(*model.Response, error) bool) {
					attempts++
					if attempts == 1 {
						if yield(&model.Response{Partial: true, Message: partial}, nil) {
							yield(&model.Response{Message: message.NewAIMessageFromText("{}")}, nil)
						}
						return
					}
					proposal := message.NewAIMessageFromText("")
					proposal.ToolCalls = []message.ToolCall{{Name: "send", ID: "two", Arguments: `{"input":"send"}`}}
					yield(&model.Response{Message: proposal}, nil)
				}
			}).Build()
			output, err := schema.NewOutputSchema("example", struct {
				Name string `json:"name" jsonschema:"required"`
			}{}, schema.WithValidationPolicy(schema.ValidationWithRetry(1)))
			require.NoError(t, err)
			transport := middleware.NewRetryMiddleware(middleware.WithMaxRetries(1), middleware.WithInitialBackoff(0))
			var options []agent.ReActOption
			if order == "schema-first" {
				options = append(options, agent.WithModelMiddleware(transport))
			} else {
				// Wrap the model, ahead of the automatic schema check.
				mdl.GenerateFunc = transport.Wrap(middleware.NewSchemaValidationMiddleware().Wrap(model.WrapFunc(mdl.GenerateFunc))).Generate
			}
			options = append(options, agent.WithTools(target), agent.WithOutputSchema(&output), agent.WithStreaming(true), agent.WithMaxIterations(2))
			workflow, err := agent.NewReAct(mdl, options...)
			require.NoError(t, err)
			messages, err := graph.Collect(workflow.Run(t.Context(), []message.Message{message.NewHumanMessageFromText("query")}))
			require.Equal(t, 1, attempts)
			require.Zero(t, target.CallCount())
			var validation *middleware.SchemaValidationError
			require.ErrorAs(t, err, &validation)
			require.Len(t, messages, 1)
			require.IsType(t, &message.AIMessageChunk{}, messages[0])
			require.Equal(t, "preview", messages[0].String())
		})
	}
}
