package mcp

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"
	"time"

	"github.com/hupe1980/agentmesh/tool"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"
)

func TestMCPDispatch(t *testing.T) {
	client, remote := mcp.NewInMemoryTransports()
	server := mcp.NewServer(&mcp.Implementation{Name: "fixture", Version: "1"}, nil)
	const args = `{"id":9007199254740993}`
	var writes atomic.Int32
	server.AddTool(&mcp.Tool{Name: "write", InputSchema: map[string]any{"type": "object"}}, func(_ context.Context, r *mcp.CallToolRequest) (*mcp.CallToolResult, error) {
		writes.Add(1)
		if string(r.Params.Arguments) != args {
			t.Errorf("received changed arguments %s", r.Params.Arguments)
		}
		return &mcp.CallToolResult{IsError: true, Content: []mcp.Content{&mcp.TextContent{Text: "declined"}}}, nil
	})
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	session, err := server.Connect(ctx, remote, nil)
	require.NoError(t, err)
	defer session.Close()
	connect := NewInMemorySessionFactory(client)
	factory := func(ctx context.Context, opts ...func(*SessionFactoryOptions)) (*mcp.ClientSession, error) {
		var cfg SessionFactoryOptions
		for _, opt := range opts {
			opt(&cfg)
		}
		if cfg.Headers["Tenant"] != "shop" {
			return nil, fmt.Errorf("missing tenant")
		}
		return connect(ctx, opts...)
	}
	headers := map[string]string{"Tenant": "shop"}
	ts := NewToolset(factory, WithHeaders(headers))
	defer ts.Close()
	tools, err := ts.ListTools(ctx, nil)
	require.NoError(t, err)
	headers["Tenant"] = "other"
	registry, err := tool.Registry(tools)
	require.NoError(t, err)
	results, err := tool.NewSequentialExecutor(registry).Execute(ctx, []tool.Call{
		{ID: "first", Name: "write", Arguments: args},
		{ID: "second", Name: "write", Arguments: args},
	})
	require.ErrorContains(t, err, "reported failure")
	require.EqualValues(t, 1, writes.Load())
	require.ErrorIs(t, results[1].Error, tool.ErrSkipped)
}
