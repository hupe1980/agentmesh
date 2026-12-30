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
	if cp == nil || cp.PauseID == "" || cp.PauseAfter || !cp.Committed || !slices.Equal(cp.PausedNodes, []string{"tool"}) {
		return nil, errors.New("agent: no pending tool batch")
	}
	raw, _ := cp.State[proposalKey.Name()].(string)
	var proposal []proposedAction
	if json.Unmarshal([]byte(raw), &proposal) != nil || len(proposal) == 0 {
		return nil, ErrProposalChanged
	}
	calls := make([]tool.Call, len(proposal))
	for i, p := range proposal {
		calls[i] = p.Call
	}
	return calls, nil
}

func (r *ToolReview) proposal(ctx context.Context, calls []tool.Call, registry map[string]tool.Tool) (string, error) {
	if len(calls) == 0 {
		return "", ErrProposalChanged
	}
	if err := tool.ValidateCalls(ctx, calls, registry); err != nil {
		return "", err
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
		if strings.TrimSpace(authority) == "" || !utf8.ValidString(authority) || !utf8.ValidString(c.ID) || !utf8.ValidString(c.Name) {
			return "", errors.New("agent: invalid authority or call identity")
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
