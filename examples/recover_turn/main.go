// Package main repairs one failed conversation append without repeating a shipment.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"reflect"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
)

func main() {
	calls, writes, err := exercise(context.Background(), "missing")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Shipments %d, memory write attempts %d\n", calls, writes)
}

type turnID struct{ session, id string }

var unresolved = errors.New("turn needs reconciliation")

// This offline fixture has an authoritative ledger and one settled writer.
// A recent-history window or vector search cannot prove absence.
type ledger struct {
	memory.Memory
	key     turnID
	records map[turnID][]message.Message
	mode    string
	writes  int
}

func (l *ledger) Store(_ context.Context, session string, turn []message.Message) error {
	if session != l.key.session {
		return unresolved
	}
	l.writes++
	if l.writes == 1 {
		switch l.mode {
		case "matching":
			l.records[l.key] = turn
		case "partial":
			l.records[l.key] = turn[:1]
		case "conflict":
			l.records[l.key] = []message.Message{turn[0], message.NewAIMessageFromText("another answer")}
		}
		return unresolved
	}
	if l.mode == "repair-failed" {
		return unresolved
	}
	l.records[l.key] = turn
	return nil
}

func (l *ledger) repair(ctx context.Context, key turnID, failed *agent.ConversationStoreError) error {
	if key != l.key || l.mode == "unknown" {
		return unresolved
	}
	if _, present := l.records[key]; !present {
		if err := l.Store(ctx, key.session, failed.Turn()); err != nil {
			return err
		}
	}
	if !reflect.DeepEqual(l.records[key], failed.Turn()) {
		return unresolved
	}
	return nil
}

func exercise(ctx context.Context, mode string) (int, int, error) {
	key := turnID{"authorized", "turn-1"}
	l := &ledger{Memory: memory.NewSimpleMemory(10), key: key, records: make(map[turnID][]message.Message), mode: mode}
	ship := testutil.NewToolBuilder("ship").WithResult("ok").Build()
	mdl := testutil.NewModelBuilder().WithToolCalls(message.ToolCall{ID: "one", Name: "ship", Arguments: "{}"}).WithResponse("Sent.").Build()
	producer, err := agent.NewReAct(mdl, agent.WithTools(ship))
	if err != nil {
		return 0, 0, err
	}
	g, err := agent.NewConversational(producer, l)
	if err != nil {
		return 0, 0, err
	}
	input := []message.Message{message.NewHumanMessageFromText("Ship order 7")}
	_, err = graph.Collect(g.Run(ctx, input, graph.WithInitialValue(agent.SessionIDKey, key.session)))
	var failed *agent.ConversationStoreError
	if errors.As(err, &failed) {
		if mode == "foreign" {
			key.session = "other"
		}
		err = l.repair(ctx, key, failed)
	}
	return ship.CallCount(), l.writes, err
}
