package integration_test

import (
	"context"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/memory"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/model"
	"github.com/hupe1980/agentmesh/model/middleware"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestTerminalArtifacts(t *testing.T) {
	f := &finishFixture{provider: "openai", reason: "limit", ship: testutil.NewToolBuilder("ship").Build()}
	mdl, err := f.model()
	require.NoError(t, err)
	cache := middleware.NewCacheMiddleware(2, func(context.Context) string { return "host" })
	search := retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) {
		return []retrieval.Document{{ID: "a", PageContent: "body"}}, nil
	})
	g, err := agent.NewRAG(mdl, search, agent.WithSkipRephrasing(), agent.WithModelMiddleware(cache))
	require.NoError(t, err)
	input := []message.Message{message.NewHumanMessageFromText("test")}
	a, err := agent.AnswerWithSources(t.Context(), g, input)
	require.ErrorIs(t, err, model.ErrNoResponse)
	require.Empty(t, a)
	mem := memory.NewSimpleMemory(10)
	cg, err := agent.NewConversational(g, mem)
	require.NoError(t, err)
	_, err = graph.Collect(cg.Run(t.Context(), input, graph.WithInitialValue(agent.SessionIDKey, "session")))
	require.ErrorIs(t, err, model.ErrNoResponse)
	history, err := mem.Recall(t.Context(), "session", memory.RecallFilter{K: 10})
	require.NoError(t, err)
	require.Empty(t, history)
	require.Zero(t, cache.Size())
	f.reason = "valid"
	_, err = agent.AnswerWithSources(t.Context(), g, input)
	require.NoError(t, err)
	require.Equal(t, 3, f.calls)
}

func TestTerminalCategories(t *testing.T) {
	for reason, want := range map[string]model.IncompleteKind{"limit": model.IncompleteLimit, "filtered": model.IncompleteFiltered, "missing": model.IncompletePartial, "mismatch": model.IncompletePartial, "opaque-marker": model.IncompleteUnsupported} {
		f := &finishFixture{provider: "openai", reason: reason, ship: testutil.NewToolBuilder("ship").Build()}
		mdl, err := f.model()
		require.NoError(t, err)
		_, err = model.Last(mdl.Generate(t.Context(), &model.Request{Messages: []message.Message{message.NewHumanMessageFromText("test")}}))
		var stop *model.IncompleteResponseError
		require.ErrorAs(t, err, &stop)
		require.Equal(t, want, stop.Kind)
		require.NotContains(t, err.Error(), "opaque-marker")
	}
}
