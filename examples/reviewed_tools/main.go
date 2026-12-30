// Package main shows the complete tool batch before a simulated host approval.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
)

type label struct {
	Order string `json:"order"`
}

func main() {
	if err := run(context.Background()); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context) error {
	const job = "order-7"
	store := checkpoint.NewInMemoryCheckpointer()
	printLabel, err := tool.NewFuncTool("label", "Print the order label", func(_ context.Context, l label) (string, error) {
		fmt.Println("Printed", l.Order)
		return "printed", nil
	})
	if err != nil {
		return err
	}
	mdl := testutil.NewModelBuilder().
		WithToolCalls(message.ToolCall{ID: "first", Name: "label", Arguments: `{"order":"7"}`}).
		WithResponse("Done.").Build()
	g, err := agent.NewReAct(mdl, agent.WithTools(printLabel), agent.WithToolReview(agent.ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "packing", Revision: 1},
		Authorize: func(_ context.Context, c tool.Call) (string, error) {
			// This demo permits one request. A service checks the caller and tenant here.
			if c.Name != "label" || c.Arguments != `{"order":"7"}` {
				return "", errors.New("request outside job scope")
			}
			return "packing/order-7/label-v1", nil
		},
	}))
	if err != nil {
		return err
	}
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("Print label 7.")}, graph.WithRunID(job)))
	var pause *graph.InterruptError
	if err == nil {
		return errors.New("expected a review")
	}
	if !errors.As(err, &pause) {
		return err
	}
	cp, err := store.Load(ctx, job)
	if err != nil {
		return err
	}
	calls, err := agent.PendingToolCalls(cp)
	if err != nil {
		return err
	}
	for _, c := range calls {
		fmt.Println("Review", c.ID, c.Name, c.Arguments)
	}
	// Simulate an authenticated reviewer accepting the displayed batch.
	decision := &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: "demo"}
	_, err = graph.Collect(g.Resume(ctx, job, graph.WithApproval(cp.PauseID, cp.PausedNodes[0], decision)))
	return err
}
