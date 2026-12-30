package agent

import (
	"context"
	"errors"
	"fmt"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/internal/review"
	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/tool"
)

// NewReAct builds a model and tool loop. Static tools are checked now.
// Dynamic tools are resolved and checked on each turn. Use [WithToolReview]
// to pause before dispatch and [WithMaxIterations] to bound graph steps.
func NewReAct(mdl model.Model, opts ...ReActOption) (*graph.Graph, error) {
	if err := validate.NotNil(mdl, "model"); err != nil {
		return nil, err
	}

	config := defaultReActOptions()
	for _, opt := range opts {
		opt.applyReAct(&config)
	}

	if err := config.validate(); err != nil {
		return nil, err
	}

	outputSchema, tools, err := prepareStructuredOutputFallback(mdl, config.outputSchema, config.tools)
	if err != nil {
		return nil, err
	}

	combinedToolset := buildCombinedToolset(tools, config.toolsets)

	modelNodeOpts := []ModelNodeOption{
		WithModelName("react-model"),
		func(c *ModelNodeConfig) {
			c.review = config.review
			c.batch = config.batch
		},
		WithModelToolset(combinedToolset),
		WithModelStreaming(config.streaming),
	}

	if len(config.modelMiddleware) > 0 {
		modelNodeOpts = append(modelNodeOpts, WithModelNodeMiddleware(config.modelMiddleware...))
	}

	// Add output schema if configured (nil when using tool fallback)
	if outputSchema != nil {
		modelNodeOpts = append(modelNodeOpts, WithModelOutputSchema(outputSchema))
	}

	if config.instructions != nil {
		modelNodeOpts = append(modelNodeOpts, func(c *ModelNodeConfig) {
			c.Instructions = config.instructions
		})
	}

	modelFn, err := NewModelNodeFunc(mdl, modelNodeOpts...)
	if err != nil {
		return nil, fmt.Errorf("agent/react: create model node: %w", err)
	}

	toolFn, err := NewToolNodeFunc(
		WithToolNodeToolset(combinedToolset),
		func(c *ToolNodeConfig) {
			c.batch = config.batch
			c.resultLimit = config.resultLimit
			if config.review != nil {
				c.beforeExecute = config.review.verify
			}
		},
		WithToolNodeMiddleware(config.toolMiddleware...),
	)
	if err != nil {
		return nil, fmt.Errorf("agent/react: create tool node: %w", err)
	}

	return buildReActGraph(modelFn, toolFn, config)
}

func (config *reActOptions) validate() error {
	if config.batch.calls < 1 || config.batch.bytes < 1 {
		return fmt.Errorf("agent: tool batch limits must both be positive")
	}
	if r := config.review; r != nil && (validate.NotNil(r.Store, "review store") != nil || r.Authorize == nil) {
		return fmt.Errorf("agent: tool review requires a store and an authorization function")
	}
	if _, err := tool.Registry(config.tools); err != nil {
		return fmt.Errorf("agent: %w", err)
	}
	for _, set := range config.toolsets {
		if err := validate.NotNil(set, "toolset"); err != nil {
			return err
		}
	}
	return nil
}

// buildCombinedToolset creates a single toolset from static tools and dynamic toolsets.
func buildCombinedToolset(staticTools []tool.Tool, toolsets []tool.Toolset) tool.Toolset {
	var allToolsets []tool.Toolset

	// Add static tools as a StaticToolset if provided
	if len(staticTools) > 0 {
		allToolsets = append(allToolsets, tool.NewStaticToolset(staticTools...))
	}

	// Add dynamic toolsets
	allToolsets = append(allToolsets, toolsets...)

	// If only one toolset, return it directly
	if len(allToolsets) == 1 {
		return allToolsets[0]
	}

	// Combine all toolsets
	if len(allToolsets) > 0 {
		return tool.Combine(allToolsets...)
	}

	// Return empty static toolset if no tools/toolsets provided
	return tool.NewStaticToolset()
}

// prepareStructuredOutputFallback checks if structured output needs to use tool-based fallback.
// If the model doesn't support native structured output but supports tools, it injects
// SetModelResponseTool to get structured output via tool calling.
//
// Returns:
//   - outputSchema: nil if using tool fallback, original schema if model supports it natively
//   - tools: original tools, possibly with SetModelResponseTool appended
//   - error: if creating the fallback tool fails
func prepareStructuredOutputFallback(
	mdl model.Model,
	outputSchema *schema.OutputSchema,
	tools []tool.Tool,
) (*schema.OutputSchema, []tool.Tool, error) {
	if outputSchema == nil {
		return nil, tools, nil
	}

	caps := mdl.Capabilities()
	if caps.StructuredOutput || !caps.Tools {
		// Model supports native structured output, or doesn't support tools (can't use fallback)
		return outputSchema, tools, nil
	}

	// Check if SetModelResponseTool is already provided by the caller
	for _, t := range tools {
		if t.Name() == "set_model_response" {
			if _, ok := t.(*tool.SetModelResponseTool); !ok {
				return nil, nil, fmt.Errorf("set_model_response is reserved for structured output")
			}
			return nil, tools, nil
		}
	}

	// Create SetModelResponseTool with the output schema
	setResponseTool, err := tool.NewSetModelResponseTool(outputSchema)
	if err != nil {
		return nil, nil, fmt.Errorf("create set_model_response tool: %w", err)
	}

	// Add to tools and clear outputSchema (will be handled via tool)
	return nil, append(tools, setResponseTool), nil
}

// buildReActGraph constructs the ReAct agent graph with nodes and middleware.
func buildReActGraph(modelFn, toolFn graph.NodeFunc, config reActOptions) (*graph.Graph, error) {
	// Build graph - MessagesKey is automatically included by graph.New
	b := graph.New()
	if r := config.review; r != nil {
		b = graph.New(proposalKey).WithWorkflow(r.Workflow.Name, r.Workflow.Revision).WithCheckpointer(r.Store, "").InterruptBefore(toolNodeName).WithNodeMiddleware(requireReviewedDispatch)
	}
	b.WithExecutor(graph.NewPregelExecutor().WithMaxSteps(config.maxIterations))
	b.Node("model", modelFn, toolNodeName, graph.END)
	b.Node(toolNodeName, toolFn, "model")
	b.Start("model")

	// Apply node middleware if provided
	if len(config.nodeMiddleware) > 0 {
		b.WithNodeMiddleware(config.checkProposal).WithNodeMiddleware(config.nodeMiddleware...)
	}

	if len(config.runMiddleware) > 0 {
		b.WithRunMiddleware(config.runMiddleware...)
	}

	return b.Build()
}

// reActOptions holds configuration for ReAct agents.
type reActOptions struct {
	review *ToolReview
	commonOptions
	tools    []tool.Tool
	toolsets []tool.Toolset
}

func defaultReActOptions() reActOptions {
	return reActOptions{
		commonOptions: commonOptions{resultLimit: defaultResultLimit, batch: defaultToolBatchLimits(), maxIterations: 10},
	}
}

// ReActOption configures a ReAct agent.
// It can be either a function or a sharedOption.
type ReActOption interface {
	applyReAct(*reActOptions)
}

// reActOptionFunc wraps a function to implement ReActOption.
type reActOptionFunc func(*reActOptions)

func (f reActOptionFunc) applyReAct(opts *reActOptions) {
	f(opts)
}

// WithTools provides static tools to the agent via options.
func WithTools(tools ...tool.Tool) ReActOption {
	return reActOptionFunc(func(c *reActOptions) {
		c.tools = append(c.tools, tools...)
	})
}

// WithToolset adds a dynamic toolset for runtime tool discovery.
// Tools are discovered from the toolset on each model invocation,
// with access to the current graph state via the View parameter.
// Multiple toolsets can be added; they will be combined.
func WithToolset(ts tool.Toolset) ReActOption {
	return reActOptionFunc(func(c *reActOptions) {
		c.toolsets = append(c.toolsets, ts)
	})
}

// A successful command supplied by node middleware cannot replace a checked
// dispatch. Tool middleware has its own check at the executor boundary.
func requireReviewedDispatch(next graph.NodeFunc) graph.NodeFunc {
	return func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		cmd, err := next(ctx, scope)
		if err == nil && scope.NodeName() == toolNodeName && !review.Completed(ctx) {
			return graph.Fail(errors.New("agent: reviewed tool dispatch did not complete"))
		}
		return cmd, err
	}
}
