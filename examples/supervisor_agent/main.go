// Package main delegates a question to a specialist using OpenAI.
// Set OPENAI_API_KEY before running this billable example.
package main

import (
	"context"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/openai"
)

func main() {
	if strings.TrimSpace(os.Getenv("OPENAI_API_KEY")) == "" {
		log.Fatal("OPENAI_API_KEY is required")
	}
	question := strings.TrimSpace(strings.Join(os.Args[1:], " "))
	if question == "" {
		question = "What is the derivative of x² + 3x + 5?"
	}
	supervisor, err := createSupervisor(openai.NewModel())
	if err != nil {
		log.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	input := []message.Message{message.NewHumanMessageFromText(question)}
	for msg, err := range supervisor.Run(ctx, input, graph.WithCommittedOnly()) {
		if err != nil {
			log.Fatal(err)
		}
		if ai, ok := msg.(*message.AIMessage); ok {
			for _, call := range ai.ToolCalls {
				fmt.Printf("Requested %s\n", call.Name)
			}
			if len(ai.ToolCalls) == 0 {
				fmt.Println(ai.String())
			}
		}
	}
}

func createSupervisor(mdl model.Model) (*graph.Graph, error) {
	opts := []agent.SupervisorOption{
		agent.WithInstructions("Delegate the question to one specialist, then relay their answer."),
		agent.WithToolBatchLimits(1, 8<<10),
		agent.WithMaxIterations(3), // One model request, one handoff, one final answer.
	}
	for _, specialist := range []struct{ name, description string }{
		{"math", "Solve math problems and explain the result briefly."},
		{"history", "Explain historical events and indicate uncertainty about disputed facts."},
		{"code", "Answer programming questions with concise examples."},
	} {
		worker, err := agent.NewReAct(mdl, agent.WithInstructions(specialist.description), agent.WithMaxIterations(1))
		if err != nil {
			return nil, err
		}
		opts = append(opts, agent.WithWorker(specialist.name, specialist.description, worker))
	}
	return agent.NewSupervisor(mdl, opts...)
}
