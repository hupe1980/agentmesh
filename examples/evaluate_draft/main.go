// Package main checks a shipment update against a local receipt.
// The evaluator receives only text and cannot run the producer again.
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/tool"
)

func main() {
	calls := 0
	producer, err := graph.New().Node("write", func(context.Context, graph.Scope) (*graph.Command, error) {
		calls++
		return graph.Reply(message.NewAIMessageFromText("Order 7 shipped.\nTracking ID 42")).End()
	}, graph.END).Start("write").Build()
	if err != nil {
		log.Fatal(err)
	}
	feedback, err := reviewDraft(context.Background(), producer)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(feedback)
	fmt.Printf("Producer invocations: %d\n", calls)
}

func reviewDraft(ctx context.Context, producer *graph.Graph) (string, error) {
	write, err := tool.HandoffToAgent("writer", "Draft an order update", producer)
	if err != nil {
		return "", err
	}
	draft, err := write.Call(ctx, `{"task":"Draft the shipping update for order 7."}`)
	if err != nil {
		return "", err
	}
	// The handoff returns a completed text reply. Keep the receipt in
	// trusted host code, separate from the draft being checked.
	return evaluate(draft.(string), "42"), nil
}

func evaluate(draft, trackingID string) string {
	for line := range strings.Lines(draft) {
		if strings.TrimSpace(line) == "Tracking ID "+trackingID {
			return "Tracking ID present."
		}
	}
	return "Add the tracking ID before sending."
}
