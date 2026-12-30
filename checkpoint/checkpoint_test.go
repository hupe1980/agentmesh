package checkpoint

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

// TestPendingWritesStructure verifies the PendingWrite structure
func TestPendingWritesStructure(t *testing.T) {
	now := time.Now()
	chkpt := &Checkpoint{
		RunID:     "test-run-001",
		Superstep: 1,
		Timestamp: now,
		State: map[string]any{
			"channel1": "value1",
		},
		PendingWrites: []PendingWrite{
			{
				NodeName:  "node1",
				Channel:   "output",
				Value:     "pending_value",
				Timestamp: now,
			},
		},
	}

	assert.Len(t, chkpt.PendingWrites, 1)
	assert.Equal(t, "node1", chkpt.PendingWrites[0].NodeName)
	assert.Equal(t, "output", chkpt.PendingWrites[0].Channel)
	assert.Equal(t, "pending_value", chkpt.PendingWrites[0].Value)
	assert.Equal(t, now, chkpt.PendingWrites[0].Timestamp)
}

func TestCheckpointFormat(t *testing.T) {
	source := Checkpoint{Workflow: Workflow{Name: "orders", Revision: 4}, RunID: "job", Superstep: 7, AnsweredNodes: []string{"ask"}}
	data, err := json.Marshal(source)
	assert.NoError(t, err)
	var decoded Checkpoint
	assert.NoError(t, json.Unmarshal(data, &decoded))
	assert.Equal(t, source, decoded)
	for _, legacy := range []string{`{}`, `{"format":1}`, `{"format":2}`, `{"format":4}`} {
		assert.ErrorContains(t, json.Unmarshal([]byte(legacy), &decoded), "unsupported checkpoint format")
		assert.Equal(t, source, decoded)
	}
}
