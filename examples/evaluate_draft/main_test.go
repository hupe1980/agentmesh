package main

import (
	"context"
	"errors"
	"testing"

	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/stretchr/testify/require"
)

func TestDraftEvaluation(t *testing.T) {
	fault := errors.New("receipt unavailable")
	for _, test := range []struct {
		name, draft string
		fault       error
		want        string
	}{
		{"complete", "Order 7 shipped.\nTracking ID 42", nil, "Tracking ID present."},
		{"wrong receipt", "Order 7 shipped.\nTracking ID 43", nil, "Add the tracking ID before sending."},
		{"incomplete", "Send another shipment now.", nil, "Add the tracking ID before sending."},
		{"lost reply", "", fault, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			calls := 0
			producer, err := graph.New().Node("ship", func(_ context.Context, s graph.Scope) (*graph.Command, error) {
				calls++
				s.Stream(message.NewAIMessageChunk("preview"))
				if test.fault != nil {
					return graph.Fail(test.fault)
				}
				return graph.Reply(message.NewAIMessageFromText(test.draft)).End()
			}, graph.END).Start("ship").Build()
			require.NoError(t, err)
			feedback, err := reviewDraft(t.Context(), producer)
			require.ErrorIs(t, err, test.fault)
			require.Equal(t, test.want, feedback)
			require.Equal(t, 1, calls)
		})
	}
}
