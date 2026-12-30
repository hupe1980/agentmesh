// Package main demonstrates pausing workflow for human input.
//
// This example shows how to:
//   - Pause execution at a specific point for human input
//   - Save state with checkpointing
//   - Resume execution with updated state
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
)

var (
	questionKey = graph.NewKey[string]("question")
	answerKey   = graph.NewKey[string]("answer")
)

func main() {
	ctx := context.Background()
	fmt.Println("=== Human Pause Example ===")
	fmt.Println("  Demonstrates pausing for human input and resuming")
	fmt.Println()

	// Create checkpointer for state persistence
	checkpointer := checkpoint.NewInMemoryCheckpointer()
	runID := "pause-run-001"

	// Build graph that pauses for human input
	g := graph.New(questionKey, answerKey)

	g.Node("ask", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		fmt.Println("  [ask] Preparing question for human...")
		return graph.Set(questionKey, "What is the capital of France?").To("wait_for_answer")
	}, "wait_for_answer")

	g.Node("wait_for_answer", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		answer := graph.Get(scope, answerKey)
		fmt.Printf("  [wait_for_answer] Answer received: %s\n", answer)
		return graph.Cmd().To("process_answer")
	}, "process_answer")

	g.Node("process_answer", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		answer := graph.Get(scope, answerKey)
		fmt.Printf("  [process_answer] Processing answer: %s\n", answer)
		if answer == "Paris" {
			fmt.Println("  [process_answer] ✓ Correct!")
		} else {
			fmt.Println("  [process_answer] ✗ Incorrect, but that's okay!")
		}
		return graph.Cmd().End()
	}, graph.END)

	g.Start("ask")

	// Interrupt before wait_for_answer to pause for human input
	g.InterruptBefore("wait_for_answer", graph.WithInputKey(answerKey))

	// Configure checkpointer
	g.WithWorkflow("human-pause", 1).WithCheckpointer(checkpointer, runID)

	compiled, err := g.Build()
	if err != nil {
		log.Fatal(err)
	}

	// First run - will pause at the interrupt point
	fmt.Println("--- First Run (will pause for input) ---")
	_, err = graph.Collect(compiled.Run(ctx, nil))
	var pause *graph.InterruptError
	if !errors.As(err, &pause) {
		log.Fatalf("expected a review request, got %v", err)
	}
	fmt.Printf("  Paused before %s\n", pause.NodeName)

	// Simulate human providing input
	fmt.Println("\n  [Human provides answer: 'Paris']")

	// Bind the answer to the question the user actually saw.
	for _, err := range compiled.Resume(ctx, runID,
		graph.WithResumeValue(pause.PauseID, "wait_for_answer", answerKey.Name(), "Paris"),
	) {
		if err != nil {
			log.Fatal(err)
		}
	}

	fmt.Println("\n  ✓ Workflow completed!")
	fmt.Println()
	fmt.Println("  Human pause pattern:")
	fmt.Println("    1. InterruptBefore(node) - pause before a node")
	fmt.Println("    2. Checkpoint saved automatically")
	fmt.Println("    3. Resume(ctx, runID, opts...) - resume with options")
	fmt.Println("    4. WithResumeValue(pauseID, node, key, value) - answer the declared input")
}
