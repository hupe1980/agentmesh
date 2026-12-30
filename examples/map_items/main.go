// Package main counts items for a variable number of order lines in one graph step.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
)

func main() {
	boxes := graph.NewKey[[]int]("boxes")
	items := graph.NewKey[[]int]("items")
	count, err := graph.NewMapNode(boxes, items, "report", graph.MapLimits{MaxItems: 64, Concurrency: 4},
		func(_ context.Context, n int) (int, error) { return n * 6, nil })
	if err != nil {
		log.Fatal(err)
	}
	report := func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		text := fmt.Sprint(graph.Get(s, items))
		return graph.Reply(message.NewAIMessageFromText(text)).End()
	}
	g, err := graph.New(boxes, items).Node("count", count, "report").Node("report", report, graph.END).Start("count").Build()
	if err != nil {
		log.Fatal(err)
	}
	reply, err := graph.Last(g.Run(context.Background(), nil, graph.WithInitialValue(boxes, []int{7, 2, 7})))
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(reply.String())
}
