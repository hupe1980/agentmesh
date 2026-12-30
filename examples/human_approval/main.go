// Package main demonstrates human-in-the-loop approval workflow.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
)

var (
	taskKey   = graph.NewKey[string]("task")
	statusKey = graph.NewKey[string]("status")
)

func main() {
	ctx := context.Background()
	fmt.Println("=== Human Approval Example ===")

	checkpointer := checkpoint.NewInMemoryCheckpointer()
	runID := "approval-workflow-001"

	// Build graph with approval checkpoint
	g := graph.New(taskKey, statusKey)

	g.Node("prepare", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		fmt.Println("  [prepare] Preparing task for approval")
		return graph.Set(taskKey, "ship order 42").
			With(graph.SetValue(statusKey, "awaiting_approval")).
			To("approve")
	}, "approve")

	// Node that requires approval before execution
	g.Node("approve", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		task := graph.Get(scope, taskKey)
		fmt.Printf("  [approve] Processing approved task: %s\n", task)
		return graph.Set(statusKey, "approved").To("execute")
	}, "execute")

	g.Node("execute", func(ctx context.Context, scope graph.Scope) (*graph.Command, error) {
		task := graph.Get(scope, taskKey)
		fmt.Printf("  [execute] Executing: %s\n", task)
		return graph.Set(statusKey, "completed").End()
	}, graph.END)

	g.Start("prepare")

	// Add interrupt before the approve node
	g.InterruptBefore("approve")

	// Configure checkpointer for resume support
	g.WithWorkflow("human-approval", 1).WithCheckpointer(checkpointer, runID)

	compiled, err := g.Build()
	if err != nil {
		log.Fatal(err)
	}

	fmt.Println("\n--- First Run (will pause for approval) ---")
	_, err = graph.Collect(compiled.Run(ctx, nil))
	var pause *graph.InterruptError
	if !errors.As(err, &pause) {
		log.Fatalf("expected a review request, got %v", err)
	}
	fmt.Printf("  Paused before %s\n", pause.NodeName)

	fmt.Println("\n--- Resume with Approval ---")
	approval := &graph.ApprovalResponse{
		Decision:  graph.ApprovalApproved,
		Reason:    "Approved by admin",
		User:      "admin@example.com",
		Timestamp: time.Now(),
	}
	for _, err := range compiled.Resume(ctx, runID, graph.WithApproval(pause.PauseID, "approve", approval)) {
		if err != nil {
			log.Fatal(err)
		}
	}
}
