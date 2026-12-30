package tool_test

import (
	"context"
	"fmt"

	"github.com/hupe1980/agentmesh/tool"
)

func ExampleRegistry() {
	type Order struct {
		Boxes int `json:"boxes"`
	}
	count, err := tool.NewFuncTool("count", "Count items in boxes of six",
		func(_ context.Context, order Order) (int, error) {
			return order.Boxes * 6, nil
		})
	if err != nil {
		panic(err)
	}
	registry, err := tool.Registry([]tool.Tool{count})
	if err != nil {
		panic(err)
	}
	executor := tool.NewParallelExecutor(registry, tool.WithMaxConcurrency(4))
	results, err := executor.Execute(context.Background(), []tool.Call{
		{ID: "boxes-7", Name: "count", Arguments: `{"boxes":7}`},
		{ID: "boxes-2", Name: "count", Arguments: `{"boxes":2}`},
	})
	if err != nil {
		panic(err)
	}
	for _, result := range results {
		fmt.Println(result.ToolCallID, result.Result, result.Error)
	}
	// Output:
	// boxes-7 42 <nil>
	// boxes-2 12 <nil>
}
