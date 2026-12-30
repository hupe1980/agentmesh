package tool

import (
	"context"
	"errors"
	"fmt"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
)

// HandoffArgs defines the arguments for agent handoff operations.
type HandoffArgs struct {
	Task string `json:"task" jsonschema:"required,description=The specific task to delegate to the agent"`
}

// HandoffResult represents the result of a handoff operation.
type HandoffResult struct {
	Output   string
	Messages []message.Message
}

// HandoffConfig configures handoff behavior.
type HandoffConfig struct {
	MaxAttempts     int
	ValidateResults bool
}

// HandoffOption configures handoff behavior.
type HandoffOption func(*HandoffConfig)

// WithMaxAttempts sets total attempts, including the first (default one).
// Only opt in when the entire worker can safely repeat.
func WithMaxAttempts(attempts int) HandoffOption {
	return func(c *HandoffConfig) {
		c.MaxAttempts = attempts
	}
}

// WithValidation enables/disables result validation.
func WithValidation(validate bool) HandoffOption {
	return func(c *HandoffConfig) {
		c.ValidateResults = validate
	}
}

// HandoffToAgent creates a tool that delegates work to a worker agent graph.
// This is the core building block for supervisor patterns with tool-based handoffs.
//
// The tool automatically handles:
//   - Message history control (only passes task + optional context)
//   - Optional retries on failures
//   - Result validation
//   - Error handling
//
// Example:
//
//	researchAgent := createResearchAgentGraph(ctx)
//	researchTool, err := tool.HandoffToAgent(
//	    "research_agent",
//	    "Use this to find information, research papers, or gather data on any topic",
//	    researchAgent,
//	    tool.WithMaxAttempts(2),
//	)
//
// The supervisor agent can then use this tool:
//
//	supervisor, err := agent.NewReAct(
//	    llm,
//	    agent.WithTools(researchTool, codeTool),
//	)
func HandoffToAgent(
	agentName string,
	agentDescription string,
	agentGraph *graph.Graph,
	options ...HandoffOption,
) (*FuncTool[HandoffArgs, string], error) {
	if agentGraph == nil {
		return nil, fmt.Errorf("tool/handoff %q: agent graph cannot be nil", agentName)
	}

	config := &HandoffConfig{
		MaxAttempts:     1,
		ValidateResults: true,
	}

	for _, opt := range options {
		opt(config)
	}

	if config.MaxAttempts < 1 {
		return nil, fmt.Errorf("tool/handoff %q: max attempts must be positive", agentName)
	}
	toolName := fmt.Sprintf("handoff_to_%s", agentName)
	toolDescription := fmt.Sprintf("Delegate work to the %s. %s", agentName, agentDescription)

	handoffFn := func(ctx context.Context, args HandoffArgs) (string, error) {
		// Validate task is provided
		if args.Task == "" {
			return "", fmt.Errorf("tool/handoff: task is required for handoff to %s", agentName)
		}

		// Execute with retry logic
		var lastErr error
		for attempt := 0; attempt < config.MaxAttempts; attempt++ {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			result, err := executeHandoff(ctx, agentGraph, args)
			if err == nil {
				if config.ValidateResults && !isValidResult(result) {
					lastErr = ErrInvalidAgentResult
					continue
				}
				return result, nil
			}
			var interrupted *graph.InterruptError
			if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &interrupted) || errors.Is(err, graph.ErrRunExists) {
				return "", err
			}
			lastErr = err
		}

		return "", fmt.Errorf("tool/handoff: handoff to %s failed after %d attempts: %w",
			agentName, config.MaxAttempts, lastErr)
	}

	return NewFuncTool(toolName, toolDescription, handoffFn)
}

// executeHandoff performs the actual agent invocation with context control.
func executeHandoff(
	ctx context.Context,
	agentGraph *graph.Graph,
	args HandoffArgs,
) (string, error) {
	// Build message list with just the task
	messages := []message.Message{
		message.NewHumanMessageFromText(args.Task),
	}

	// Execute the worker agent graph (assumes graph is already built)
	lastMsg, err := graph.Last(agentGraph.Run(ctx, messages))
	if err != nil {
		return "", fmt.Errorf("tool/handoff: agent execution failed: %w", err)
	}

	if lastMsg == nil {
		return "", ErrNoAgentMessages
	}

	return lastMsg.String(), nil
}

// isValidResult checks if the agent returned a meaningful result.
func isValidResult(result string) bool {
	return result != "" && result != "error" && result != "failed"
}
