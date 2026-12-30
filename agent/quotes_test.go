package agent

import (
	"context"
	"strings"
	"testing"

	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func quoteDocs(docs ...retrieval.Document) retrieval.Retriever {
	return retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) { return docs, nil })
}

func TestQuoteSelection(t *testing.T) {
	r := testutil.NewConversationRecorder()
	m := testutil.NewModelBuilder().WithRecorder(r).WithResponse(`[{"quote":"three","source":2},{"source":1,"quote":"two"}]`).Build()
	docs := quoteDocs(retrieval.Document{PageContent: strings.Repeat("omitted", 400)}, retrieval.Document{ID: "private", PageContent: "two", Metadata: map[string]any{"hidden": "marker"}}, retrieval.Document{ID: "private", PageContent: "three"})
	got, err := FindQuotes(t.Context(), m, docs, "question", WithQuoteLimits(2, 180))
	require.NoError(t, err)
	require.Len(t, got, 2)
	require.Equal(t, Source{Number: 2, Rank: 3, ID: "private"}, got[0].Source)
	require.Equal(t, Source{Number: 1, Rank: 2, ID: "private"}, got[1].Source)
	r.AssertRequestCount(t, 1)
	messages := r.LastRequest().Messages
	require.Equal(t, "question", messages[len(messages)-1].String())
	for _, m := range messages {
		for _, marker := range []string{"private", "omitted", "marker"} {
			require.NotContains(t, m.String(), marker)
		}
	}
}

func TestQuoteAbstention(t *testing.T) {
	for _, tc := range []struct {
		body, reply string
		calls       int
		invalid     bool
	}{
		{"", "unused", 0, false}, {"answer", "[]", 1, false}, {"answer", "null", 1, true}, {"answer", strings.Repeat("x", 16385), 1, true},
		{"answer", `[{"source":1,"quote":"answer"},{"source":4,"quote":"x"}]`, 1, true},
	} {
		r := testutil.NewConversationRecorder()
		m := testutil.NewModelBuilder().WithRecorder(r).WithResponse(tc.reply).Build()
		got, err := FindQuotes(t.Context(), m, quoteDocs(retrieval.Document{PageContent: tc.body}), "question")
		require.Empty(t, got)
		if tc.invalid {
			require.ErrorIs(t, err, ErrInvalidQuote)
		} else {
			require.NoError(t, err)
		}
		r.AssertRequestCount(t, tc.calls)
	}
}
