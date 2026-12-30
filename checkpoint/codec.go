package checkpoint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/hupe1980/agentmesh/message"
)

const snapshotFormat = 3

// A reader that ignores the deadline could dispatch early.
const scheduledFormat = 4

type snapshot Checkpoint

// Store value kinds separately so a user's "type" key remains ordinary data.
type wire struct {
	*snapshot
	Format       int               `json:"format"`
	Kinds        map[string]string `json:"kinds,omitempty"`
	PendingKinds map[int]string    `json:"pendingKinds,omitempty"`
}

func encodeValue(v any) (any, string) {
	switch v := v.(type) {
	case message.Message:
		return message.ToSerializable(v), "message"
	case []message.Message:
		out := make([]*message.SerializableMessage, len(v))
		for i, x := range v {
			out[i] = message.ToSerializable(x)
		}
		return out, "messages"
	}
	return v, ""
}

// MarshalJSON encodes the format version and message kinds alongside state.
func (cp Checkpoint) MarshalJSON() ([]byte, error) {
	cp.State = maps.Clone(cp.State)
	cp.PendingWrites = slices.Clone(cp.PendingWrites)
	w := wire{snapshot: (*snapshot)(&cp), Format: snapshotFormat, Kinds: map[string]string{}, PendingKinds: map[int]string{}}
	if !cp.WaitUntil.IsZero() {
		w.Format = scheduledFormat
	}
	for k, v := range cp.State {
		if x, kind := encodeValue(v); kind != "" {
			cp.State[k] = x
			w.Kinds[k] = kind
		}
	}
	for i, v := range cp.PendingWrites {
		if x, kind := encodeValue(v.Value); kind != "" {
			cp.PendingWrites[i].Value = x
			w.PendingKinds[i] = kind
		}
	}
	return json.Marshal(w)
}

func decodeValue(v any, kind string) (any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	switch kind {
	case "message":
		return message.UnmarshalMessage(data)
	case "messages":
		var items []*message.SerializableMessage
		if err = json.Unmarshal(data, &items); err != nil {
			return nil, err
		}
		out := make([]message.Message, len(items))
		for i, x := range items {
			out[i], err = message.FromSerializable(x)
			if err != nil {
				return nil, err
			}
		}
		return out, nil
	}
	return nil, fmt.Errorf("unknown checkpoint value kind %q", kind)
}

// UnmarshalJSON restores messages and keeps numbers exact until the graph decodes typed state.
func (cp *Checkpoint) UnmarshalJSON(data []byte) error {
	var result snapshot
	w := wire{snapshot: &result}
	d := json.NewDecoder(bytes.NewReader(data))
	d.UseNumber()
	if err := d.Decode(&w); err != nil {
		return err
	}
	expected := snapshotFormat
	if !result.WaitUntil.IsZero() {
		expected = scheduledFormat
	}
	if w.Format != expected {
		return fmt.Errorf("unsupported checkpoint format %d", w.Format)
	}
	for k, kind := range w.Kinds {
		v, err := decodeValue(result.State[k], kind)
		if err != nil {
			return err
		}
		if _, ok := result.State[k]; !ok {
			return fmt.Errorf("missing state key %q", k)
		}
		result.State[k] = v
	}
	for i, kind := range w.PendingKinds {
		if i < 0 || i >= len(result.PendingWrites) {
			return fmt.Errorf("invalid pending index %d", i)
		}
		v, err := decodeValue(result.PendingWrites[i].Value, kind)
		if err != nil {
			return err
		}
		result.PendingWrites[i].Value = v
	}
	if err := (*Checkpoint)(&result).validateWait(); err != nil {
		return err
	}
	if err := (*Checkpoint)(&result).validateStop(); err != nil {
		return err
	}
	*cp = Checkpoint(result)
	return nil
}

// HasPendingApprovals reports whether the latest record needs a decision.
func (cp *Checkpoint) HasPendingApprovals() bool {
	return cp.PendingDecision || len(cp.PausedNodes) > 0 || (cp.ApprovalMetadata != nil && len(cp.ApprovalMetadata.PendingApprovals) > 0)
}

// History collects the decisions associated with each saved round.
func History(records []*Checkpoint, err error) ([]ApprovalRecord, error) {
	if err != nil {
		return nil, err
	}
	var out []ApprovalRecord
	// Stores list the newest step first. Return decisions in execution order.
	for i := len(records) - 1; i >= 0; i-- {
		cp := records[i]
		if cp.ApprovalMetadata != nil {
			out = append(out, cp.ApprovalMetadata.ApprovalHistory...)
		}
	}
	return out, nil
}
