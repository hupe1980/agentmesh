package graph

import (
	"errors"
	"github.com/hupe1980/agentmesh/message"
	"time"
)

// Command is what a node returns: state updates and next targets.
//
// DESIGN NOTE - High-Level Workflow Control:
// Command is a graph-layer abstraction that combines state updates
// (Updates) with routing decisions (Next). It provides workflow control
// semantics with BSP state management guarantees.
//
// KEY CHARACTERISTICS:
//   - Specifies both state updates AND routing targets
//   - Graph-specific semantics (not generic like pregel.Message)
//   - Always uses Updates (map[string]any) for state changes
//   - Converted to pregel.Message[Updates] by executor adapter
//
// RELATIONSHIP TO PREGEL LAYER:
// The executor adapter (pregelVertexAdapter.Run in executor.go) converts
// Command into pregel.Message[Updates] for BSP execution. The Command.Updates
// become Message.Data, and Command.Next becomes the Message.To field.
//
// Create with:
//   - To("next")                     - just routing
//   - Set(key, val).To("next")       - with updates
//   - Fail(err)                      - error
//
// Example - simple routing:
//
//	return graph.To("next")
//	return graph.To(graph.END)
//
// Example - with one update:
//
//	return graph.Set(StatusKey, "done").To("next")
//
// Example - with multiple updates:
//
//	return graph.Set(Key1, val1).
//	    With(graph.SetValue(Key2, val2)).
//	    To("next")
//
// Example - conditional:
//
//	if done {
//	    return graph.To(graph.END)
//	}
//	return graph.Set(CountKey, count+1).To("process")
//
// Example - error:
//
//	if err != nil {
//	    return graph.Fail(err)
//	}
type Command struct {
	waitUntil time.Time
	Updates   Updates  // State changes
	Next      []string // Next nodes to execute (or END)
}

// To creates a Command that routes to the specified targets without updates.
//
// Example:
//
//	return graph.To("next")
//	return graph.To(graph.END)
//	return graph.To("a", "b")  // parallel
func To(targets ...string) (*Command, error) {
	return &Command{Updates: nil, Next: targets}, nil
}

// Fail returns an error without a command.
//
// Example:
//
//	if err != nil {
//	    return graph.Fail(err)
//	}
func Fail(err error) (*Command, error) {
	return nil, err
}

// -----------------------------------------------------------------------------
// CommandBuilder - fluent builder for commands with updates
// -----------------------------------------------------------------------------

// CommandBuilder accumulates updates before creating a Command.
type CommandBuilder struct {
	waitUntil   time.Time
	invalidWait bool
	updates     Updates
}

// Cmd creates an empty CommandBuilder for incremental building.
// Use this when you need to build commands conditionally.
//
// Example:
//
//	cmd := graph.Cmd()
//	if turn >= maxTurns {
//	    return cmd.To(graph.END)
//	}
//
//	resp, err := model.Generate(ctx, req)
//	if err != nil {
//	    return graph.Fail(err)
//	}
//
//	cmd.With(graph.SetValue(TurnKey, turn+1))
//	return graph.Reply(resp.Message).To("next")
func Cmd() *CommandBuilder {
	return &CommandBuilder{updates: make(Updates)}
}

// With applies a type-safe update function to the builder.
// Use with SetValue, AppendValue for compile-time type checking.
//
// Example:
//
//	cmd.With(graph.SetValue(statusKey, "done"))   // ✅ Type-safe
//	cmd.With(graph.SetValue(statusKey, 42))       // ❌ Compile error
func (b *CommandBuilder) With(fn func(*CommandBuilder) *CommandBuilder) *CommandBuilder {
	return fn(b)
}

// SetValue returns a type-safe update function for use with With().
// The generic parameter T is inferred from Key[T], ensuring type safety.
//
// Example:
//
//	cmd.With(graph.SetValue(statusKey, "done"))   // ✅ Type-safe
//	cmd.With(graph.SetValue(statusKey, 42))       // ❌ Compile error
func SetValue[T any](key Key[T], value T) func(*CommandBuilder) *CommandBuilder {
	return func(b *CommandBuilder) *CommandBuilder {
		b.updates[key.Name()] = value
		return b
	}
}

// Set creates a CommandBuilder with a typed value (starter function).
// The generic parameter T is inferred from Key[T], ensuring type safety.
//
// For list keys with AppendReducer, pass a slice containing the new items.
// The reducer will merge them with the existing list.
//
// Example:
//
//	graph.Set(statusKey, "done").To("next")           // ✅ Type-safe
//	graph.Set(myListKey, []Item{item}).To("next")     // ✅ Appends via reducer
func Set[T any](key Key[T], value T) *CommandBuilder {
	return &CommandBuilder{
		updates: Updates{key.Name(): value},
	}
}

// WaitUntil defers all successors until the given absolute time. Use it on
// one scheduling node with a checkpointer and no after-review. The host
// resumes the job when due. It does not sleep inside the node.
func (b *CommandBuilder) WaitUntil(at time.Time) *CommandBuilder {
	at = at.UTC()
	if !b.waitUntil.IsZero() || at.IsZero() || at.Year() < 1 || at.Year() > 9999 {
		b.invalidWait = true
	}
	b.waitUntil = at
	return b
}

// To creates a Command with the accumulated updates and specified targets.
//
// Example:
//
//	return graph.Set(key, val).To("next")
func (b *CommandBuilder) To(targets ...string) (*Command, error) {
	if b.invalidWait {
		return Fail(errors.New("graph: expected one valid deadline"))
	}
	if !b.waitUntil.IsZero() {
		if len(targets) == 0 {
			return Fail(errors.New("graph: wait requires a successor"))
		}
		for _, target := range targets {
			if target == END {
				return Fail(errors.New("graph: cannot wait at end"))
			}
		}
	}
	return &Command{Updates: b.updates, Next: targets, waitUntil: b.waitUntil}, nil
}

// End is shorthand for To(END).
//
// Example:
//
//	return graph.Set(key, val).End()
func (b *CommandBuilder) End() (*Command, error) {
	return b.To(END)
}

// Reply creates a CommandBuilder that appends a message to the conversation history.
// This is a convenience function for the most common agent operation: adding a response.
//
// Example:
//
//	// Simple reply and end
//	return graph.Reply(message.NewAIMessageFromText("Hello!")).End()
//
//	// Reply and continue to next node
//	return graph.Reply(aiMessage).To("tools")
//
//	// Reply with additional state updates
//	return graph.Reply(aiMessage).With(graph.SetValue(turnKey, turn+1)).To("next")
func Reply(msg message.Message) *CommandBuilder {
	return &CommandBuilder{
		updates: Updates{messagesKey.Name(): []message.Message{msg}},
	}
}

// ReplyAll creates a CommandBuilder that appends multiple messages to the conversation history.
// Useful when you need to add multiple messages at once (e.g., tool results).
//
// Example:
//
//	toolResults := []graph.Message{result1, result2}
//	return graph.ReplyAll(toolResults...).To("agent")
func ReplyAll(msgs ...message.Message) *CommandBuilder {
	return &CommandBuilder{
		updates: Updates{messagesKey.Name(): msgs},
	}
}
