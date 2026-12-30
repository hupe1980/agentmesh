package agent

import (
	"context"
	"fmt"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	modelmw "github.com/hupe1980/agentmesh/model/middleware"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/tool"
)

// ModelNodeConfig holds configuration for creating a model node function.
type ModelNodeConfig struct {
	batch        toolBatchLimits
	review       *ToolReview
	Name         string                      // Executor name for identification
	Middleware   []model.Middleware          // Model middleware chain
	Instructions *Instructions               // Dynamic instructions (supports templates and providers)
	Tools        []tool.Tool                 // Static tools for this node
	Toolset      tool.Toolset                // Dynamic toolset for runtime tool discovery
	OutputSchema *schema.OutputSchema        // Optional schema for structured output generation
	ToolTarget   string                      // Target node when tool calls are present (default: "tool")
	NextTarget   string                      // Target node when no tool calls (default: graph.END)
	Stream       bool                        // Enable streaming mode for real-time output
	ResponseKey  *graph.Key[message.Message] // Optional state key to store the final response message
}

// ModelNodeOption configures a ModelNodeConfig.
type ModelNodeOption func(*ModelNodeConfig)

// WithModelName sets the executor name for identification in logs and tracing.
func WithModelName(name string) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.Name = name
	}
}

// WithModelNodeMiddleware adds middleware to the model executor chain.
func WithModelNodeMiddleware(middleware ...model.Middleware) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.Middleware = append(c.Middleware, middleware...)
	}
}

// WithModelInstructions sets instructions from a template string for this model node.
// Uses Go text/template syntax - placeholders like {{.userName}} are substituted from state.
func WithModelInstructions(templateStr string) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		inst := NewInstructions(templateStr)
		c.Instructions = &inst
	}
}

// WithModelInstructionsFunc sets instructions from a dynamic function for this model node.
// Use when instructions need complex logic or access to graph state beyond template substitution.
func WithModelInstructionsFunc(f func(context.Context, graph.Scope) (string, error)) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		inst := NewInstructionsFromFunc(f)
		c.Instructions = &inst
	}
}

// WithModelTools sets static tools available to the model for this node.
// For dynamic tool discovery, use WithModelToolset instead.
func WithModelTools(tools ...tool.Tool) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.Tools = tools
	}
}

// WithModelToolset sets a dynamic toolset for runtime tool discovery.
// Tools are discovered on each invocation with access to the current graph state.
func WithModelToolset(ts tool.Toolset) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.Toolset = ts
	}
}

// WithModelOutputSchema sets a structured output schema for the model node.
// The schema constrains the model to generate valid JSON matching the schema.
// Only works with models that support structured output (check model.Capabilities().StructuredOutput).
// For agent-level configuration, use WithOutputSchema instead.
func WithModelOutputSchema(outputSchema *schema.OutputSchema) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.OutputSchema = outputSchema
	}
}

// WithToolTarget sets the target node when tool calls are present.
// Default is "tool".
func WithToolTarget(target string) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.ToolTarget = target
	}
}

// WithNextTarget sets the target node when there are no tool calls.
// Default is graph.END.
func WithNextTarget(target string) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.NextTarget = target
	}
}

// WithModelStreaming enables streaming mode for real-time output.
// When enabled, partial responses are streamed via the graph's stream writer,
// allowing real-time display of AI responses as they're generated.
func WithModelStreaming(enabled bool) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.Stream = enabled
	}
}

// WithModelResponseKey sets a state key to store the final response message.
// The final message will be stored in state using graph.SetValue(key, message).
// This allows other nodes to access the model's response via graph.Get(scope, key).
//
// Example:
//
//	var ResponseKey = graph.NewKey[message.Message]("model_response")
//	modelFn, _ := agent.NewModelNodeFunc(model,
//	    agent.WithModelResponseKey(ResponseKey))
func WithModelResponseKey(key graph.Key[message.Message]) ModelNodeOption {
	return func(c *ModelNodeConfig) {
		c.ResponseKey = &key
	}
}

// NewModelNodeFunc creates a graph.NodeFunc that executes a model.
// Direct nodes enforce the default limits in [WithToolBatchLimits].
//
// The function:
//   - Creates a model executor with the provided model and middleware
//   - Extracts messages from state
//   - Discovers tools from the configured Toolset (or uses static Tools)
//   - Resolves instructions (supports templates with state placeholders)
//   - Collects and appends tool instructions from InstructionProvider tools
//   - Builds a Request with messages + configuration
//   - Delegates execution to the executor
//   - Routes based on tool calls in the response
//
// Routing logic:
//   - If the AI message contains tool calls -> routes to tool target (default: "tool")
//   - Otherwise -> routes to next target (default: graph.END)
//
// Example with static tools:
//
//	modelFn, err := agent.NewModelNodeFunc(myModel,
//	    agent.WithModelName("gpt-4"),
//	    agent.WithModelInstructions("You are a helpful assistant"),
//	    agent.WithModelTools(searchTool, calculatorTool))
//
// Example with middleware:
//
//	modelFn, err := agent.NewModelNodeFunc(myModel,
//	    agent.WithModelNodeMiddleware(loggingMiddleware, retryMiddleware),
//	    agent.WithModelToolset(mcpToolset))
//
// Example with custom routing:
//
//	modelFn, err := agent.NewModelNodeFunc(myModel,
//	    agent.WithNextTarget("validator"),  // Route to validator instead of END
//	    agent.WithToolTarget("tool_executor"))  // Custom tool node
//
//nolint:gocyclo // Model node configuration logic; complexity is inherent to feature set
func NewModelNodeFunc(mdl model.Model, opts ...ModelNodeOption) (graph.NodeFunc, error) {
	if err := validate.NotNil(mdl, "model"); err != nil {
		return nil, err
	}

	cfg := &ModelNodeConfig{
		batch:      defaultToolBatchLimits(),
		Name:       "model",
		ToolTarget: toolNodeName,
		NextTarget: graph.END,
	}

	for _, opt := range opts {
		opt(cfg)
	}

	// Create executor with name
	executor := model.NewExecutor(mdl, model.WithExecutorName(cfg.Name))

	// Apply user-provided middleware first
	if len(cfg.Middleware) > 0 {
		executor = model.Chain(executor, cfg.Middleware...)
	}

	// Wrap the chain so every schema correction also runs caller middleware.
	if cfg.OutputSchema != nil && cfg.OutputSchema.Validation != nil && cfg.OutputSchema.Validation.Enabled {
		executor = model.Chain(executor, modelmw.NewSchemaValidationMiddleware())
	}

	return func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		// Resolve tools: use Toolset if provided, otherwise fall back to static Tools
		var tools []tool.Tool
		if cfg.Toolset != nil {
			var err error
			tools, err = cfg.Toolset.ListTools(ctx, scope)
			if err != nil {
				return graph.Fail(fmt.Errorf("failed to list tools: %w", err))
			}
		} else {
			tools = cfg.Tools
		}

		registry, err := tool.Registry(tools)
		if err != nil {
			return graph.Fail(err)
		}
		// Resolve base instructions if configured
		var instructions string
		if cfg.Instructions != nil {
			var err error
			instructions, err = cfg.Instructions.Resolve(ctx, scope)
			if err != nil {
				return graph.Fail(fmt.Errorf("failed to resolve instructions: %w", err))
			}
		}

		// Collect and append tool instructions from InstructionProvider tools
		// (e.g., SetModelResponseTool adds instructions for structured output)
		if toolInstructions := tool.CollectInstructions(tools); toolInstructions != "" {
			if instructions != "" {
				instructions = instructions + "\n\n" + toolInstructions
			} else {
				instructions = toolInstructions
			}
		}

		// Get messages from state using type-safe key
		messages := scope.Messages()

		// Build request with messages + node configuration
		req := &model.Request{
			Messages:     messages,
			Instructions: instructions,
			Tools:        tools,
			OutputSchema: cfg.OutputSchema,
			Stream:       cfg.Stream,
		}

		// Execute via the executor with streaming support
		// Partial chunks are streamed immediately via scope.Stream()
		// Only the final complete message is added to state
		var finalResp *model.Response
		for resp, err := range executor.Generate(ctx, req) {
			if err != nil {
				return graph.Fail(err)
			}

			if resp == nil || validate.NotNil(resp.Message, "model response") != nil {
				return graph.Fail(model.ErrNoResponse)
			}
			if resp.Partial {
				// Stream partial chunks immediately for real-time output
				// Convert AIMessage to AIMessageChunk so consumers can distinguish
				// streaming chunks from the final complete message
				// EventNodeStream is published by the graph executor
				if aiMsg, ok := resp.Message.(*message.AIMessage); ok {
					chunk := message.NewAIMessageChunk(aiMsg.String())
					scope.Stream(chunk)
				} else {
					scope.Stream(resp.Message)
				}
			} else {
				// Keep final response for state
				finalResp = resp
			}
		}

		if finalResp == nil {
			return graph.Fail(model.ErrNoResponse)
		}

		// A structured answer ends this turn. Never dispatch sibling actions.
		answer, err := resolveAnswer(ctx, finalResp.Message, tools)
		if err != nil {
			return graph.Fail(err)
		}
		if ai, ok := answer.(*message.AIMessage); ok && len(ai.ToolCalls) > 0 {
			return cfg.propose(ctx, ai, registry)
		}

		// Route to configured next target (default: END)
		// Store final message to state key (only for non-tool-call responses)
		cmd := graph.Reply(answer)
		if cfg.ResponseKey != nil {
			cmd = cmd.With(graph.SetValue(*cfg.ResponseKey, answer))
		}
		return cmd.To(cfg.NextTarget)
	}, nil
}

func (cfg *ModelNodeConfig) propose(ctx context.Context, ai *message.AIMessage, registry map[string]tool.Tool) (*graph.Command, error) {
	if err := cfg.batch.check(ai.ToolCalls); err != nil {
		return graph.Fail(err)
	}
	cmd := graph.Reply(ai)
	if cfg.review != nil {
		proposal, err := cfg.review.proposal(ctx, convertToolCalls(ai.ToolCalls), registry)
		if err != nil {
			return graph.Fail(err)
		}
		cmd.With(graph.SetValue(proposalKey, proposal))
	}
	return cmd.To(cfg.ToolTarget)
}

func resolveAnswer(ctx context.Context, msg message.Message, tools []tool.Tool) (message.Message, error) {
	for _, candidate := range tools {
		output, ok := candidate.(*tool.SetModelResponseTool)
		if !ok {
			continue
		}
		if !message.HasToolCalls(msg) {
			// A model can return JSON directly even when using tool fallback.
			if _, err := output.Call(ctx, msg.String()); err != nil {
				return nil, err
			}
			return msg, nil
		}
		calls := msg.(*message.AIMessage).ToolCalls
		for _, call := range calls {
			if call.Name != output.Name() {
				continue
			}
			if len(calls) != 1 {
				return nil, fmt.Errorf("structured answer must be the only tool call")
			}
			if _, err := output.Call(ctx, call.Arguments); err != nil {
				return nil, err
			}
			return message.NewAIMessageFromText(call.Arguments), nil
		}
	}
	return msg, nil
}
