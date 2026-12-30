package checkpoint

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestStoppedCheckpoint(t *testing.T) {
	t0 := time.Now().UTC()
	for _, kind := range []StopKind{StopDenied, StopReconcile, StopClosed} {
		stop := &Stop{Kind: kind, PauseID: "p", Phase: "before", Nodes: []string{"tool"}}
		rec := ApprovalRecord{PauseID: "p", Timestamp: t0, User: "u", NodeName: "tool", Decision: "approved"}
		if kind == StopDenied {
			rec.NodeName, rec.Decision, rec.Nodes, rec.Phase = "", "denied", []string{"tool"}, "before"
		} else {
			stop.Count = 2
			stop.Statuses = []Outcome{Returned, Unknown}
			if kind == StopClosed {
				stop.Closure = &Closure{User: "reviewer", CaseID: "ticket-7", Timestamp: t0}
			}
		}
		cp := Checkpoint{RunID: "job", Superstep: 1, Turn: Turn{Limit: 2}, Committed: true, Stop: stop,
			ApprovalMetadata: &ApprovalMetadata{ApprovalHistory: []ApprovalRecord{rec}}}
		require.NoError(t, cp.ValidateIdentity())
		data, err := json.Marshal(cp)
		require.NoError(t, err)
		var got Checkpoint
		require.NoError(t, json.Unmarshal(data, &got))
		require.Equal(t, cp, got)
		require.False(t, got.HasPendingApprovals())
		for _, mutate := range []func(*Checkpoint){
			func(c *Checkpoint) { c.Finished = true },
			func(c *Checkpoint) { c.NextNodes = []string{"tool"} },
			func(c *Checkpoint) { c.PendingDecision = true },
			func(c *Checkpoint) { c.Stop.PauseID = "other" },
			func(c *Checkpoint) { c.ApprovalMetadata = nil },
			func(c *Checkpoint) { c.Stop.Statuses = []Outcome{"false"} },
			func(c *Checkpoint) { c.Stop.Statuses = []Outcome{Skipped, "other"} },
			func(c *Checkpoint) { c.Stop.Kind = "foreign" },
			func(c *Checkpoint) { c.Stop.Nodes = []string{"tool", "tool"} },
			func(c *Checkpoint) { c.Stop.Closure = &Closure{CaseID: "\n"} },
			func(c *Checkpoint) { c.ApprovalMetadata.ApprovalHistory[0].User = " " },
		} {
			bad := copyCheckpoint(&got)
			mutate(bad)
			require.Error(t, bad.ValidateIdentity())
		}
		require.NoError(t, got.ValidateIdentity())
	}
	var old Checkpoint
	require.ErrorContains(t, json.Unmarshal([]byte(`{"format":2}`), &old), "unsupported")
}
