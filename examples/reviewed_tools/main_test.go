package main

import (
	"bytes"
	"testing"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/stretchr/testify/require"
)

func TestReviewedOrder(t *testing.T) {
	for action, want := range map[string]string{"approve": "Printed 7", "deny": "Denied", "defer": "Pending", "reconcile": "Confirmed label-7. Closed case-7."} {
		t.Run(action, func(t *testing.T) {
			var out bytes.Buffer
			require.NoError(t, run(t.Context(), &out, action))
			require.Contains(t, out.String(), want)
		})
	}
}
func TestReviewScope(t *testing.T) {
	// A foreign selection must fail before attempting to access storage.
	var unavailable checkpoint.Checkpointer
	for _, req := range []struct{ tenant, id string }{{"shop-b", job}, {"shop-a", "order-8"}} {
		_, err := loadOrder(t.Context(), unavailable, req.tenant, req.id)
		require.ErrorIs(t, err, errForbidden)
	}
}
