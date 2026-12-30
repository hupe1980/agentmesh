package agent

import (
	"context"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/schema"
	"github.com/hupe1980/agentmesh/tool"
)

type commonOptions struct {
	resultLimit     int
	batch           toolBatchLimits
	instructions    *Instructions // Dynamic instructions (supports templates and providers)
	maxIterations   int
	outputSchema    *schema.OutputSchema
	streaming       bool                   // Enable streaming mode for real-time output
	nodeMiddleware  []graph.NodeMiddleware // Node-level middleware (wraps each node)
	runMiddleware   []graph.RunMiddleware
	modelMiddleware []model.Middleware
	toolMiddleware  []tool.Middleware
}

// SharedOption wraps a function that modifies commonOptions and implements
// both ReActOption and SupervisorOption interfaces.
//
// This allows common option functions (like WithInstructions) to work with any agent
// type that embeds commonOptions, eliminating the need for type-prefixed functions
// like "WithSupervisorInstructions" or "WithReActInstructions".
type SharedOption func(*commonOptions)

// Implement ReActOption interface
func (s SharedOption) applyReAct(opts *reActOptions) {
	s(&opts.commonOptions)
}

// Implement SupervisorOption interface
func (s SharedOption) applySupervisor(opts *supervisorOptions) {
	s(&opts.commonOptions)
}

// Implement RAGOption interface
func (s SharedOption) applyRAG(opts *ragOptions) {
	s(&opts.commonOptions)
}

// Common option functions that work for both ReAct and Supervisor agents.
// They return sharedOption which can be converted to either option type.

// WithInstructions sets instructions from a template string.
// Uses Go text/template syntax - placeholders like {{.userName}} are substituted from state.
//
// Example:
//
//	WithInstructions("You are helping {{.userName}}. Task: {{default \"general\" .task}}")
func WithInstructions(templateStr string) SharedOption {
	return func(c *commonOptions) {
		inst := NewInstructions(templateStr)
		c.instructions = &inst
	}
}

// WithInstructionsFunc sets instructions from a dynamic function.
// Use when instructions need complex logic or external data beyond template substitution.
//
// Example:
//
//	WithInstructionsFunc(func(ctx context.Context, scope graph.Scope) (string, error) {
//	    user := graph.Get(scope, UserKey)
//	    if user.IsPremium {
//	        return "You are a premium assistant...", nil
//	    }
//	    return "You are a helpful assistant...", nil
//	})
func WithInstructionsFunc(f func(context.Context, graph.Scope) (string, error)) SharedOption {
	return func(c *commonOptions) {
		inst := NewInstructionsFromFunc(f)
		c.instructions = &inst
	}
}

// WithToolResultLimit sets the total model-facing tool body bytes per group
// for ReAct and supervisor. The default is 64 KiB. Excess stops publication
// after execution and cannot roll back tool effects.
func WithToolResultLimit(maxBytes int) SharedOption {
	return func(c *commonOptions) { c.resultLimit = maxBytes }
}

// WithToolBatchLimits bounds the actions in each model reply for [NewReAct]
// and [NewSupervisor]. The defaults are 32 calls and 64 KiB in total across
// their IDs, names and argument strings. Both limits must be positive.
// A sole structured final answer is exempt. The entire batch is rejected
// on overflow, before review or execution.
func WithToolBatchLimits(maxCalls, maxBytes int) SharedOption {
	return func(c *commonOptions) {
		c.batch = toolBatchLimits{calls: maxCalls, bytes: maxBytes}
	}
}

// WithMaxIterations caps graph steps per turn, including work before a pause.
// Each model or tool node consumes one step. The default is ten.
func WithMaxIterations(n int) SharedOption {
	return func(c *commonOptions) {
		if n > 0 {
			c.maxIterations = n
		}
	}
}

// WithNodeMiddleware adds node-level middleware to the graph for any agent type.
// Node middleware wraps each node execution and runs for every node.
// Use WithRunMiddleware to wrap the whole run.
func WithNodeMiddleware(middleware ...graph.NodeMiddleware) SharedOption {
	return func(c *commonOptions) {
		c.nodeMiddleware = append(c.nodeMiddleware, middleware...)
	}
}

// WithModelMiddleware adds middleware to the model executor for any agent type.
func WithModelMiddleware(middleware ...model.Middleware) SharedOption {
	return func(c *commonOptions) {
		c.modelMiddleware = append(c.modelMiddleware, middleware...)
	}
}

// WithToolMiddleware adds middleware to the tool executor for any agent type.
func WithToolMiddleware(middleware ...tool.Middleware) SharedOption {
	return func(c *commonOptions) {
		c.toolMiddleware = append(c.toolMiddleware, middleware...)
	}
}

// WithRunMiddleware wraps Run, Resume and Continue. The first middleware
// added is outermost. Resume and Continue pass nil as the input slice.
func WithRunMiddleware(middleware ...graph.RunMiddleware) SharedOption {
	return func(c *commonOptions) {
		c.runMiddleware = append(c.runMiddleware, middleware...)
	}
}

// WithOutputSchema sets a structured output schema for any agent type.
// The schema constrains the model to generate valid JSON matching the schema.
func WithOutputSchema(outputSchema *schema.OutputSchema) SharedOption {
	return func(c *commonOptions) {
		c.outputSchema = outputSchema
	}
}

// WithStreaming enables streaming mode for real-time output.
// When enabled, partial responses are streamed via the graph's stream writer,
// allowing real-time display of AI responses as they're generated.
//
// Range over the run iterator to receive chunks and complete messages.
func WithStreaming(enabled bool) SharedOption {
	return func(c *commonOptions) {
		c.streaming = enabled
	}
}
