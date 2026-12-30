package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/checkpoint"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
	"github.com/hupe1980/agentmesh/tool"
)

var (
	// ErrProposalChanged prevents an approval from following a changed tool,
	// argument, recipient scope or application revision.
	ErrProposalChanged = errors.New("agent: tool proposal changed since review")
	proposalKey        = graph.NewKey[string]("_agentmesh_review")
)

// ToolReview pauses each complete action batch before execution. Authorize
// runs when proposing and again before dispatch. It must reject disallowed
// calls and return a stable, non-secret scope and tool revision for allowed
// calls. Change this value when the tenant or tool semantics change.
type ToolReview struct {
	Store     checkpoint.Checkpointer
	Workflow  checkpoint.Workflow
	Authorize func(context.Context, tool.Call) (string, error)
	// ValidateBatch optionally checks shared business rules such as one
	// request per order. It receives a detached, ordered copy after
	// preflight and before Authorize, both on proposal and on approval.
	ValidateBatch func(context.Context, []tool.Call) error
}

// WithToolReview enables durable review on a ReAct agent. Start each job
// with graph.WithRunID. Use PendingToolCalls to display the stored batch.
func WithToolReview(review ToolReview) ReActOption {
	return reActOptionFunc(func(o *reActOptions) { o.review = &review })
}

type proposedAction struct {
	Call       tool.Call
	Definition string
	Authority  string
}

// PendingToolCalls returns an independent copy of the proposed calls. Load
// the current checkpoint using the authenticated user's authorized run ID.
// Display the calls together with cp.PauseID and submit one group decision.
func PendingToolCalls(cp *checkpoint.Checkpoint) ([]tool.Call, error) {
	if cp.ValidateIdentity() != nil || cp.Stop != nil || cp.Finished || cp.PauseID == "" || cp.PauseAfter || !cp.Committed ||
		!slices.Equal(cp.PausedNodes, []string{toolNodeName}) || !slices.Equal(cp.NextNodes, cp.PausedNodes) ||
		cp.ApprovalMetadata == nil || len(cp.ApprovalMetadata.PendingApprovals) != 1 || cp.ApprovalMetadata.PendingApprovals[toolNodeName] == nil {
		return nil, errors.New("agent: no pending tool batch")
	}
	return storedCalls(cp)
}

// CallOutcome pairs an original action with the local executor's observation.
// Check the receiving service for evidence of the actual effect.
type CallOutcome struct {
	Call   tool.Call
	Status checkpoint.Outcome
}

// UnresolvedToolCalls reads an independent copy of a stopped batch. Load the
// latest checkpoint under the host's job guard. A crash before status recording
// leaves every call unknown, even when no request reached the receiver.
func UnresolvedToolCalls(cp *checkpoint.Checkpoint) ([]CallOutcome, error) {
	if cp.ValidateIdentity() != nil || cp.Stop == nil || cp.Stop.Kind != checkpoint.StopReconcile ||
		!slices.Equal(cp.Stop.Nodes, []string{toolNodeName}) {
		return nil, errors.New("agent: no unresolved tool batch")
	}
	calls, err := storedCalls(cp)
	if err != nil || len(calls) != cp.Stop.Count {
		return nil, ErrProposalChanged
	}
	out := make([]CallOutcome, len(calls))
	for i, call := range calls {
		out[i] = CallOutcome{Call: call, Status: checkpoint.Unknown}
		if cp.Stop.Statuses != nil {
			out[i].Status = cp.Stop.Statuses[i]
		}
	}
	return out, nil
}

func storedCalls(cp *checkpoint.Checkpoint) ([]tool.Call, error) {
	messages, _ := cp.State[graph.MessagesKeyName].([]message.Message)
	raw, _ := cp.State[proposalKey.Name()].(string)
	return proposalCalls(messages, raw)
}

func proposalCalls(messages []message.Message, raw string) ([]tool.Call, error) {
	if len(messages) == 0 {
		return nil, ErrProposalChanged
	}
	ai, _ := messages[len(messages)-1].(*message.AIMessage)
	var proposal []proposedAction
	if ai == nil || len(ai.ToolCalls) == 0 || json.Unmarshal([]byte(raw), &proposal) != nil || len(proposal) != len(ai.ToolCalls) {
		return nil, ErrProposalChanged
	}
	calls := convertToolCalls(ai.ToolCalls)
	seen := make(map[string]bool, len(calls))
	for i, p := range proposal {
		c := calls[i]
		if p.Call != c || seen[c.ID] || !p.valid() {
			return nil, ErrProposalChanged
		}
		seen[c.ID] = true
	}
	return calls, nil
}

func (p proposedAction) valid() bool {
	var def tool.Definition
	c := p.Call
	return strings.TrimSpace(c.ID) != "" && strings.TrimSpace(c.Name) != "" && strings.TrimSpace(p.Authority) != "" &&
		strings.HasPrefix(strings.TrimSpace(c.Arguments), "{") && json.Valid([]byte(c.Arguments)) &&
		json.Unmarshal([]byte(p.Definition), &def) == nil && def.Type == "function" && def.Function.Name == c.Name && def.Function.Parameters != nil
}

func (r *ToolReview) proposal(ctx context.Context, calls []tool.Call, registry map[string]tool.Tool) (string, error) {
	if len(calls) == 0 {
		return "", ErrProposalChanged
	}
	if err := tool.ValidateCalls(ctx, calls, registry); err != nil {
		return "", err
	}
	// A malformed identity must never reach either host policy callback.
	for _, c := range calls {
		if !utf8.ValidString(c.ID) || !utf8.ValidString(c.Name) {
			return "", errors.New("agent: invalid tool call identity")
		}
	}
	if r.ValidateBatch != nil {
		if err := r.ValidateBatch(ctx, slices.Clone(calls)); err != nil {
			return "", fmt.Errorf("validate tool batch: %w", err)
		}
	}
	actions := make([]proposedAction, len(calls))
	for i, c := range calls {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		authority, err := r.Authorize(ctx, c)
		if err != nil {
			return "", fmt.Errorf("authorize %q: %w", c.Name, err)
		}
		if strings.TrimSpace(authority) == "" || !utf8.ValidString(authority) {
			return "", errors.New("agent: invalid authority")
		}
		def, err := json.Marshal(registry[c.Name].Definition())
		if err != nil {
			return "", fmt.Errorf("describe %q: %w", c.Name, err)
		}
		actions[i] = proposedAction{Call: c, Definition: string(def), Authority: authority}
	}
	encoded, err := json.Marshal(actions)
	return string(encoded), err
}

func (r *ToolReview) verify(ctx context.Context, s graph.Scope, calls []tool.Call, registry map[string]tool.Tool) error {
	current, err := r.proposal(ctx, calls, registry)
	if err != nil {
		return err
	}
	if current != graph.Get(s, proposalKey) {
		return ErrProposalChanged
	}
	return nil
}
