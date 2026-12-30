package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/event"
	"github.com/hupe1980/agentmesh/graph"
	graphmw "github.com/hupe1980/agentmesh/graph/middleware"
	"github.com/hupe1980/agentmesh/logging"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/tool"
	toolmw "github.com/hupe1980/agentmesh/tool/middleware"
	"github.com/hupe1980/agentmesh/trace"
	"github.com/hupe1980/agentmesh/viz"
	"github.com/stretchr/testify/require"
)

type traceCapture struct {
	mu      sync.Mutex
	records []string
}

func (c *traceCapture) Tracer(string) trace.Tracer { return c }
func (c *traceCapture) Start(ctx context.Context, name string, attrs ...trace.Attr) (context.Context, trace.Span) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.records = append(c.records, fmt.Sprint(name, attrs))
	return ctx, c
}

func (c *traceCapture) End(err error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if err != nil {
		c.records = append(c.records, err.Error())
	}
}

func TestDiagnosticPrivacy(t *testing.T) {
	for _, mode := range []string{"success", "failure", "uncertain", "panic", "model"} {
		t.Run(mode, func(t *testing.T) { checkDiagnosticPrivacy(t, mode) })
	}
}

func checkDiagnosticPrivacy(t *testing.T, mode string) {
	t.Helper()
	const marker = "synthetic-private-"
	var logs bytes.Buffer
	logger := slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	adapter := logging.NewSlogAdapter(logger)
	tracer := &traceCapture{}
	server, err := viz.NewServer(viz.Config{})
	require.NoError(t, err)
	ctx := viz.NewGraphEventHandler(server, "job").SubscribeToGraph(t.Context())
	ctx = trace.WithProvider(logging.WithLogger(ctx, adapter), tracer)
	var live []event.Event
	var mu sync.Mutex
	event.BusFromContext(ctx).Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
		mu.Lock()
		defer mu.Unlock()
		live = append(live, e)
		return nil
	}))
	cause := errors.New(marker + "cause")
	lookup := testutil.NewToolBuilder("lookup").WithCall(func(context.Context, string) (any, error) {
		switch mode {
		case "success":
			return marker + "result", nil
		case "panic":
			panic(marker + "panic")
		case "uncertain":
			return nil, errors.Join(tool.ErrSkipped, tool.ErrOutcomeUnknown, cause)
		default:
			return nil, cause
		}
	}).Build()
	m := testutil.NewModelBuilder()
	if mode == "model" {
		m.WithError(cause)
	} else {
		m.WithToolCalls(message.ToolCall{ID: marker + "id", Name: "lookup", Arguments: `{"input":"synthetic-private-argument"}`}).WithResponse("done")
	}
	g, err := agent.NewReAct(m.Build(), agent.WithTools(lookup), agent.WithNodeMiddleware(graphmw.LoggingMiddleware(logger)), agent.WithToolMiddleware(toolmw.NewAuditMiddleware(adapter)))
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(ctx, []message.Message{message.NewHumanMessageFromText(marker + "prompt")}, graph.WithRunID("job")))
	switch mode {
	case "success":
		require.NoError(t, err)
	case "panic":
		require.ErrorContains(t, err, marker+"panic")
	default:
		require.ErrorIs(t, err, cause)
	}
	saved, err := server.GetEvents("job", 0)
	require.NoError(t, err)
	require.NotEmpty(t, saved)
	require.NotEmpty(t, live)
	require.NotEmpty(t, tracer.records)
	require.NotEmpty(t, logs.String())
	for sink, val := range map[string]any{"logs": logs.String(), "live": live, "inspector": saved, "spans": tracer.records} {
		data, err := json.Marshal(val)
		require.NoError(t, err)
		require.NotContains(t, string(data), marker, sink)
		if mode == "uncertain" {
			require.Contains(t, string(data), "outcome_unknown", sink)
		}
	}
}

func TestNodePanicEvent(t *testing.T) {
	bus := event.NewBus()
	var seen []event.Event
	bus.Subscribe(event.HandlerFunc(func(_ context.Context, e event.Event) error {
		seen = append(seen, e)
		return nil
	}), event.EventNodeComplete, event.EventNodeError)
	g, err := graph.New().Node("work", func(context.Context, graph.Scope) (*graph.Command, error) {
		panic("private panic")
	}, graph.END).Start("work").Build()
	require.NoError(t, err)
	_, err = graph.Collect(g.Run(event.WithBus(t.Context(), bus), nil))
	require.ErrorContains(t, err, "private panic")
	require.Len(t, seen, 1)
	require.Equal(t, event.EventNodeError, seen[0].Type)
	require.Equal(t, "failed", seen[0].Error)
}
