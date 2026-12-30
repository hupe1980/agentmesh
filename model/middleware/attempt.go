package middleware

import (
	"context"

	"github.com/hupe1980/agentmesh/model"
)

// One attempt forwards previews immediately and retains at most one final
// response until the producer finishes. A nil final and nil error means the
// consumer stopped. Neither wrapper may call yield again in that case.
type attempt struct {
	final   *model.Response
	err     error
	visible bool
}

func runAttempt(ctx context.Context, next model.Executor, req *model.Request, yield func(*model.Response, error) bool) attempt {
	if err := ctx.Err(); err != nil {
		return attempt{err: err}
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	var a attempt
	for resp, err := range next.Generate(ctx, req) {
		if err == nil {
			err = ctx.Err()
		}
		if err != nil {
			cancel()
			return attempt{visible: a.visible, err: err}
		}
		if resp == nil || resp.Message == nil || a.final != nil {
			cancel()
			return attempt{visible: a.visible, err: &model.IncompleteResponseError{Kind: model.IncompletePartial}}
		}
		if !resp.Partial {
			a.final = resp
			continue
		}
		a.visible = true
		if !yield(resp, nil) {
			// Cancel before leaving the range body. The producer may wait
			// for its context while unwinding after yield returned false.
			cancel()
			return a
		}
	}
	if err := ctx.Err(); err != nil {
		a.err = err
	} else if a.final == nil {
		a.err = &model.IncompleteResponseError{Kind: model.IncompletePartial}
	}
	return a
}
