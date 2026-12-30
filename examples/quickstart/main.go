// Package main runs one model turn, one local tool, and a final model turn.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
)

type Order struct {
	Boxes int `json:"boxes"`
}

func main() {
	count, err := tool.NewFuncTool("count", "Count items in boxes of six",
		func(_ context.Context, order Order) (int, error) {
			return order.Boxes * 6, nil
		})
	if err != nil {
		log.Fatal(err)
	}

	mdl := testutil.NewModelBuilder().
		WithToolCalls(message.ToolCall{ID: "1", Name: "count", Arguments: `{"boxes":7}`}).
		WithResponse("Ship 42 items.").Build()
	workflow, err := agent.NewReAct(mdl, agent.WithTools(count), agent.WithMaxIterations(3))
	if err != nil {
		log.Fatal(err)
	}

	input := []message.Message{message.NewHumanMessageFromText("Pack seven boxes.")}
	for msg, err := range workflow.Run(context.Background(), input) {
		if err != nil {
			log.Fatal(err)
		}
		if !message.HasToolCalls(msg) {
			fmt.Println(msg.String())
		}
	}
}
