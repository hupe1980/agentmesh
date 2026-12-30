// Run with go run ./examples/conversational_agent. No provider or API key is needed.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"strings"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
)

func main() {
	if err := run(context.Background(), os.Stdout); err != nil {
		log.Fatal(err)
	}
}

// A local graph lets us inspect what the model would see on each turn.
func answer(_ context.Context, s graph.Scope) (*graph.Command, error) {
	const prefix = "My name is "
	reply := "I don't know your name yet."
	if strings.HasPrefix(s.LastMessage().String(), prefix) {
		reply = "I'll remember that."
	} else {
		for _, m := range s.Messages() {
			if m.Type() != message.TypeHuman {
				continue
			}
			if name, ok := strings.CutPrefix(m.String(), prefix); ok {
				reply = "Your name is " + name + "."
			}
		}
	}
	return graph.Reply(message.NewAIMessageFromText(reply)).End()
}

func run(ctx context.Context, w io.Writer) error {
	base, err := graph.New().Node("answer", answer, graph.END).Start("answer").Build()
	if err != nil {
		return err
	}
	chat, err := agent.NewConversational(base, memory.NewSimpleMemory(20))
	if err != nil {
		return err
	}
	for _, turn := range []struct{ id, text string }{
		{"first", "My name is Alice"},
		{"first", "What is my name?"},
		{"second", "What is my name?"},
	} {
		input := []message.Message{message.NewHumanMessageFromText(turn.text)}
		reply, err := graph.Last(chat.Run(ctx, input, graph.WithInitialValue(agent.SessionIDKey, turn.id)))
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintf(w, "%s → %s\n", turn.id, reply.String()); err != nil {
			return err
		}
	}
	return nil
}
