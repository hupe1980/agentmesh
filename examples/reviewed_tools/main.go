// Package main simulates an authenticated operator reviewing an order label.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"os"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
)

const (
	job     = "order-7"
	request = `{"order":"7","key":"label-7"}`
)

var errForbidden = errors.New("order outside reviewer scope")

type label struct {
	Order string `json:"order"`
	Key   string `json:"key"`
}

// Resolve the tenant and reviewer from trusted host context in a service.
func loadOrder(ctx context.Context, s checkpoint.Checkpointer, tenant, id string) (*checkpoint.Checkpoint, error) {
	if tenant != "shop-a" || id != job {
		return nil, errForbidden
	}
	return s.Load(ctx, id)
}

func main() {
	action := "approve"
	if len(os.Args) > 1 {
		action = os.Args[1]
	}
	if err := run(context.Background(), os.Stdout, action); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, out io.Writer, action string) error {
	const tenant, reviewer = "shop-a", "operator-1"
	store := checkpoint.NewInMemoryCheckpointer()
	// Simulate the printer's receipt ledger, separate from workflow state.
	receipts := map[string]label{}
	printLabel, err := tool.NewFuncTool("label", "Print the order label", func(_ context.Context, l label) (string, error) {
		if prior, ok := receipts[l.Key]; ok {
			if prior != l {
				return "", errors.New("business key reused for another label")
			}
			return l.Key, nil
		}
		receipts[l.Key] = l
		fmt.Fprintln(out, "Printed", l.Order)
		if action == "reconcile" {
			return "", tool.ErrOutcomeUnknown
		}
		return l.Key, nil
	})
	if err != nil {
		return err
	}
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "first", Name: "label", Arguments: request}).WithResponse("Done.").Build()
	g, err := agent.NewReAct(mdl, agent.WithTools(printLabel), agent.WithToolReview(agent.ToolReview{
		Store: store, Workflow: checkpoint.Workflow{Name: "packing", Revision: 1},
		Authorize: func(_ context.Context, c tool.Call) (string, error) {
			if c.Name != "label" || c.Arguments != request {
				return "", errForbidden
			}
			return tenant + "/label-v1", nil
		},
	}))
	if err != nil {
		return err
	}
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("Print label 7.")}, graph.WithRunID(job)))
	var pause *graph.InterruptError
	if err == nil {
		return errors.New("missing review")
	}
	if !errors.As(err, &pause) {
		return fmt.Errorf("expected review: %w", err)
	}
	cp, err := loadOrder(ctx, store, tenant, job)
	if err != nil {
		return err
	}
	calls, err := agent.PendingToolCalls(cp)
	if err != nil {
		return err
	}
	for _, call := range calls {
		fmt.Fprintln(out, "Review", call.ID, call.Name, call.Arguments)
	}
	switch action {
	case "defer":
		fmt.Fprintln(out, "Pending")
		return nil
	case "deny":
		if err := g.Reject(ctx, job, cp.PauseID, reviewer); err != nil {
			return err
		}
		fmt.Fprintln(out, "Denied")
		return nil
	case "approve", "reconcile":
	default:
		return errors.New("choose approve, deny, defer or reconcile")
	}
	decision := &graph.ApprovalResponse{Decision: graph.ApprovalApproved, User: reviewer}
	_, err = graph.Collect(g.Resume(ctx, job, graph.WithApproval(cp.PauseID, "tool", decision)))
	if !errors.Is(err, graph.ErrReconciliationRequired) {
		return err
	}

	// The worker has stopped. Inspect the receiver before closing this job.
	head, err := loadOrder(ctx, store, tenant, job)
	if err != nil {
		return err
	}
	outcomes, err := agent.UnresolvedToolCalls(head)
	if err != nil {
		return err
	}
	expected := label{Order: "7", Key: "label-7"}
	if len(outcomes) != 1 || outcomes[0].Call != calls[0] || receipts[expected.Key] != expected {
		return errors.New("receipt mismatch, keep case open")
	}
	if err := g.CloseReview(ctx, job, cp.PauseID, reviewer, "case-7"); err != nil {
		return err
	}
	fmt.Fprintln(out, "Confirmed label-7. Closed case-7.")
	return nil
}
