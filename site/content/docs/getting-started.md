+++
title = "Getting started"
description = "Watch one tool call and a final answer without connecting to a provider."
weight = 10
[extra]
group = "Start here"
example = "quickstart"
+++

## Run the example

Use Go 1.26.10 or later. The first run downloads Go modules. The example runs locally without an API key.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.1.0
```

```text
42
Ship 42 items.
```

The first line comes from a real Go function. The second comes from a scripted model.
Change the number of boxes in the tool arguments and only the first line changes.

## Install in a new project

In an empty directory, create a module and install the agent package.

```sh
go mod init example.org/packing
go get github.com/hupe1980/agentmesh/agent@v0.1.0
```

Save the following as `main.go`, then run `go mod tidy` and `go run .`.

```go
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
```

## Try a failure

Set `WithMaxIterations(2)`. The first step requests the tool and the second executes
it. You see the tool result and a step limit error. Restore the budget to three
to let the model answer. A real request also needs a deadline and authorization
inside the tool.

## Use a provider

Keep the tool and graph code. Replace the scripted model with a provider such as
the one in [basic_agent](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/basic_agent/main.go). That example needs
`OPENAI_API_KEY` and can incur charges. Never put the key in message history.

## Explore examples

[Parallel tasks](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/parallel_tasks/) uses no model.
[Human approval](https://github.com/hupe1980/agentmesh/tree/v0.1.0/examples/human_approval/) saves a pause before it executes
a protected operation. Both run locally.
