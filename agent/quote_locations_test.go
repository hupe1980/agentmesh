package agent

import (
	"testing"

	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/stretchr/testify/require"
)

func TestQuoteLocations(t *testing.T) {
	const body = "Rückgabe 🧾\nErstattung in fünf Tagen. aaa"
	for _, reply := range []string{
		`[{"source":1,"quote":"fünf Tagen"}]`,
		`[{"source":1,"quote":"aa"}]`, `[{"source":1,"quote":"never"}]`, `[{"source":0,"quote":"aaa"}]`,
		`[{"source":1,"quote":"aaa","id":"url"}]`, `[{"source":1,"source":1,"quote":"aaa"}]`,
		`[{"source":1,"quote":"aaa"}] extra`, `[{"source":1,"quote":"aaa"},{"source":1,"quote":"aaa"}]`, `[{"source":1,"quote":"\ud800"}]`,
	} {
		got, err := FindQuotes(t.Context(), testutil.NewModelBuilder().WithResponse(reply).Build(), quoteDocs(retrieval.Document{PageContent: body}), "query")
		if reply == `[{"source":1,"quote":"fünf Tagen"}]` {
			require.NoError(t, err)
			require.Len(t, got, 1)
			q := got[0]
			require.Equal(t, 29, q.Start)
			require.Equal(t, "fünf Tagen", body[q.Start:q.End])
			require.Equal(t, "fünf Tagen", q.Text)
		} else {
			require.Empty(t, got)
			require.ErrorIs(t, err, ErrInvalidQuote)
		}
	}
}
