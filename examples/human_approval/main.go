// Package main pauses before shipping and simulates a named reviewer.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
)

func main() {
	ctx := context.Background()
	const runID, reviewer = "order-42", "operator-1"
	task := graph.NewKey[string]("task")
	store := checkpoint.NewInMemoryCheckpointer()
	g, err := graph.New(task).
		Node("prepare", func(context.Context, graph.Scope) (*graph.Command, error) {
			return graph.Set(task, "ship order 42").To("ship")
		}, "ship").
		Node("ship", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
			fmt.Println("Approved", graph.Get(s, task))
			return graph.To(graph.END)
		}, graph.END).
		Start("prepare").InterruptBefore("ship").
		WithWorkflow("human-approval", 1).WithCheckpointer(store, runID).Build()
	if err != nil {
		log.Fatal(err)
	}
	_, err = graph.Collect(g.Run(ctx, nil))
	var pause *graph.InterruptError
	if !errors.As(err, &pause) {
		log.Fatalf("expected review, got %v", err)
	}
	cp, err := store.Load(ctx, runID)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println("Review", cp.State[task.Name()])
	switch {
	case len(os.Args) == 2 && os.Args[1] == "deny":
		if err := g.Reject(ctx, runID, pause.PauseID, reviewer); err != nil {
			log.Fatal(err)
		}
		fmt.Println("Denied")
	case len(os.Args) == 1:
		decision := &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: reviewer}
		_, err = graph.Collect(g.Resume(ctx, runID, graph.WithApproval(pause.PauseID, "ship", decision)))
		if err != nil {
			log.Fatal(err)
		}
	default:
		log.Fatal("usage: human_approval [deny]")
	}
}
