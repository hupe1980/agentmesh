// Package main counts model calls for repeated questions in two warehouses.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model/middleware"
	"github.com/hupe1980/agentmesh/testutil"
)

type scopeKey struct{}

func answerScope(ctx context.Context) string {
	scope, _ := ctx.Value(scopeKey{}).(string)
	return scope
}

func main() {
	cache := middleware.NewCacheMiddleware(2, answerScope)
	calls := middleware.NewTokenCounterMiddleware()
	mdl := testutil.NewModelBuilder().WithGenerator(testutil.WrapSimpleGenerate(
		func(ctx context.Context, _ []message.Message) (message.Message, error) {
			switch answerScope(ctx) {
			case "north-v1":
				return message.NewAIMessageFromText("Dock 3"), nil
			case "south-v1":
				return message.NewAIMessageFromText("Dock 5"), nil
			default:
				return nil, fmt.Errorf("unknown warehouse")
			}
		})).Build()

	// The counter sits inside the cache, so it only sees model calls.
	workflow, err := agent.NewReAct(mdl, agent.WithModelMiddleware(cache, calls))
	if err != nil {
		log.Fatal(err)
	}
	input := []message.Message{message.NewHumanMessageFromText("Where do returns arrive?")}
	for _, scope := range []string{"north-v1", "north-v1", "south-v1", "north-v1"} {
		// In a service, authorize the caller and resolve this value in the host.
		ctx := context.WithValue(context.Background(), scopeKey{}, scope)
		answer, err := graph.Last(workflow.Run(ctx, input))
		if err != nil {
			log.Fatal(err)
		}
		fmt.Printf("%s  %s  model calls %d\n", scope, answer.String(), calls.CallCount())
	}
}
