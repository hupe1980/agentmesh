// Command tool_bundles selects a complete, authorized group of read-only tools
// before starting a model turn. No provider credentials are needed.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"time"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
)

type request struct {
	Order string `json:"order"`
}

func fixture(permitted func(string) bool, read func(string)) *catalog {
	c := &catalog{groups: []bundle{
		{"delivery", "Track an order", []string{"order", "track", "tracking", "where", "parcel", "shipment"}, []string{"lookup", "tracking"}},
		{"returns", "Check a return", []string{"order", "return", "refund", "exchange", "policy"}, []string{"lookup", "returns"}},
		{"credit", "Private credit", []string{"credit", "private"}, []string{"lookup", "credit"}},
	}}
	names := make([]string, 0, 100)
	names = append(names, "lookup", "tracking")
	for i := range 97 {
		names = append(names, fmt.Sprintf("info%d", i))
	}
	names = append(names, "returns")
	for _, name := range names {
		if !permitted(name) {
			continue
		}
		t, err := tool.NewFuncTool(name, "Read order data for "+name, func(ctx context.Context, r request) (string, error) {
			if err := ctx.Err(); err != nil {
				return "", err
			}
			if !permitted(name) || r.Order != "42" {
				return "", errors.New("read denied")
			}
			read(name)
			return "Read complete", nil
		})
		if err != nil {
			panic(err)
		}
		c.tools = append(c.tools, t)
	}
	return c
}

func modelFor(names ...string) *testutil.ModelBuilder {
	calls := make([]message.ToolCall, len(names))
	for i, name := range names {
		calls[i] = message.ToolCall{ID: fmt.Sprint(i + 1), Name: name, Arguments: `{"order":"42"}`}
	}
	return testutil.NewModelBuilder().WithToolCalls(calls...).WithResponse("Done.")
}

func run(ctx context.Context, r selection, m model.Model) error {
	if len(r.Tools) == 0 {
		return errChoice
	}
	g, err := agent.NewReAct(m, agent.WithTools(r.Tools...), agent.WithMaxIterations(3))
	if err != nil {
		return err
	}
	_, err = graph.Last(g.Run(ctx, []message.Message{message.NewHumanMessageFromText("Check order 42.")}))
	return err
}

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := fixture(func(string) bool { return true }, func(name string) { fmt.Println("Read", name) })
	var s session
	r, err := s.start(c, "Help with my order", time.Now())
	if err != nil {
		log.Fatal(err)
	}
	if r.Ask != nil {
		fmt.Println("Choose", r.Ask.Labels)
		// The fixture user selects the delivery task.
		r, err = s.answer(c, r.Ask, "Track an order", time.Now())
		if err != nil {
			log.Fatal(err)
		}
	}
	fmt.Printf("Sending %d of %d tools (%d JSON bytes)\n", len(r.Tools), len(c.tools), r.Bytes)
	if err = run(ctx, r, modelFor("lookup", "tracking").Build()); err != nil {
		log.Fatal(err)
	}
}
