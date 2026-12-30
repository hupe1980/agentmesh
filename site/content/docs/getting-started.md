+++
title = "Getting started"
description = "Run a Go agent with a typed tool and a scripted model. The first example needs no API key or external service."
weight = 10
[extra]
group = "Start here"
example = "quickstart"
+++

## How do I run a Go agent without an API key?

Use Go 1.26.10 or later. The first run downloads Go modules. The example runs locally without an API key.

```sh
go run github.com/hupe1980/agentmesh/examples/quickstart@v0.3.0
```

```text
42
Ship 42 items.
```

The Go tool computes `42`. The scripted model supplies the closing sentence.
Change `boxes` to `8` in the program below. Only the tool result changes to `48`.

## Compare return policies

[Try the interactive comparison](../../returns.html). Check which order line changes when you switch channels, then inspect the highlighted source wording. The [Go walkthrough](@/docs/field-review.md) shows how to reproduce it.

## Install in a new project

In an empty directory, create a module and install the agent package.

```sh
go mod init example.org/packing
go get github.com/hupe1980/agentmesh/agent@v0.3.0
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

Set `agent.WithMaxIterations(2)`. The first step requests the tool and the second executes
it. You see the tool result and a step limit error. Start a new run with three steps
to let the model answer. A real request also needs a deadline and authorization
inside the tool.

## Use a provider

Keep the tool and graph code. Replace the scripted model with a provider such as
the one in [basic_agent](https://github.com/hupe1980/agentmesh/blob/v0.3.0/examples/basic_agent/main.go). That example needs
`OPENAI_API_KEY` and can incur charges. Never put the key in message history.

## Explore examples

[Parallel tasks](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/parallel_tasks/) uses no model.
[Human approval](https://github.com/hupe1980/agentmesh/tree/v0.3.0/examples/human_approval/) saves a pause before it executes
a protected operation. Both run locally.
