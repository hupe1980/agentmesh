// Package main shows how to resolve the sources of a completed RAG answer.
// It uses a fixed local model and an already authorized set of records.
package main

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
)

func main() {
	// In a service, scope search and title lookup to the authenticated user.
	titles := map[string]string{
		"returns/v3": "Returns guide",
		"refunds/v2": "Refund policy",
	}
	search := retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) {
		return []retrieval.Document{
			{ID: "returns/v3", PageContent: "Return items within 30 days."},
			{PageContent: strings.Repeat("x", 1024)}, // exceeds the prompt budget
			{ID: "refunds/v2", PageContent: "Refunds take five business days."},
		}, nil
	})
	mdl := testutil.NewModelBuilder().WithResponse("Allow five business days [2].").Build()
	rag, err := agent.NewRAG(mdl, search, agent.WithGroundingMode(agent.GroundingCitation),
		agent.WithEvidenceLimits(3, 512))
	if err != nil {
		log.Fatal(err)
	}

	input := []message.Message{message.NewHumanMessageFromText("How long does a refund take?")}
	answer, err := agent.AnswerWithSources(context.Background(), rag, input)
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(answer.Text)
	fmt.Println("Passages supplied to the model")
	for _, source := range answer.Sources {
		title, allowed := titles[source.ID]
		if source.ID == "" || !allowed {
			continue
		}
		fmt.Printf("[%d] %s (retrieval rank %d)\n", source.Number, title, source.Rank)
	}
}
