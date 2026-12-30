package main

import (
	"context"
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/graph"
	"github.com/hupe1980/agentmesh/message"
)

type clause struct {
	ID, Prefix, Mark, Suffix string
	Days                     int
}

type row struct {
	Label                 string
	Days                  int
	Before, After, Reason string
	Changed               bool
}

type view struct {
	Rows     []row
	Evidence [2]clause
}

type page struct {
	Mail, Store view
	Ask         bool
}

func bind(p policy, r rule, qs []agent.Quote) clause {
	missing := clause{ID: p.ID}
	start := strings.Index(p.Body, r.Wording)
	if start < 0 || r.Wording == "" || strings.Contains(p.Body[start+1:], r.Wording) {
		return missing
	}
	end := start + len(r.Wording)
	found := false
	for _, q := range qs {
		if q.Text != r.Wording {
			continue
		}
		if found || q.Source.ID != p.ID || q.Source.Number != 1 || q.Start != start || q.End != end {
			return missing
		}
		found = true
	}
	if !found {
		return missing
	}
	return clause{p.ID, p.Body[:start], r.Wording, p.Body[end:], r.Days}
}

func decide(item line, sources [2]clause) row {
	r := row{Label: item.Label, Days: item.Age, Reason: "Same"}
	outcome := func(c clause) string {
		switch {
		case item.Kind != "hat":
			return "No rule"
		case item.Age < 0 || item.Age > 36500:
			return "Invalid age"
		case c.Mark == "":
			return "Missing " + c.ID
		case item.Age <= c.Days:
			return "Eligible"
		default:
			return "Outside window"
		}
	}
	r.Before, r.After = outcome(sources[0]), outcome(sources[1])
	switch {
	case item.Kind != "hat" || item.Age < 0 || item.Age > 36500:
		r.Reason = "Check manually"
	case sources[0].Mark == "":
		r.Reason = "Check R1"
	case sources[1].Mark == "":
		r.Reason = "Check R2"
	case r.Before != r.After:
		r.Changed = true
		r.Reason = "Changed"
	}
	return r
}

type selector func(context.Context, policy) ([]agent.Quote, error)

func compare(ctx context.Context, items []line, pick selector) (page, error) {
	var p page
	if len(items) == 0 || len(items) > 8 {
		return p, errors.New("expected one to eight items")
	}
	for _, item := range items {
		s := item.Label
		if len(s) > 100 || !utf8.ValidString(s) || strings.TrimSpace(s) == "" || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return p, errors.New("invalid item label")
		}
	}
	for i, rev := range revisions {
		if err := ctx.Err(); err != nil {
			return page{}, err
		}
		qs, err := pick(ctx, rev)
		if err != nil {
			qs = nil
		}
		p.Mail.Evidence[i] = bind(rev, rev.Mail, qs)
		p.Store.Evidence[i] = bind(rev, rev.Store, qs)
	}
	for _, v := range []*view{&p.Mail, &p.Store} {
		if err := v.evaluate(ctx, items); err != nil {
			return page{}, err
		}
	}
	p.Ask = !slices.Equal(p.Mail.Rows, p.Store.Rows)
	return p, nil
}

func (v *view) evaluate(ctx context.Context, items []line) error {
	in := graph.NewKey[[]line]("items")
	out := graph.NewKey[[]row]("rows")
	mapper, err := graph.NewMapNode(in, out, "show", graph.MapLimits{MaxItems: 8, Concurrency: 2}, func(_ context.Context, item line) (row, error) {
		return decide(item, v.Evidence), nil
	})
	if err != nil {
		return err
	}
	show := func(_ context.Context, s graph.Scope) (*graph.Command, error) {
		v.Rows = graph.Get(s, out)
		return graph.Reply(message.NewAIMessageFromText("Compared")).End()
	}
	g, err := graph.New(in, out).Node("check", mapper, "show").Node("show", show, graph.END).Start("check").Build()
	if err != nil {
		return err
	}
	_, err = graph.Last(g.Run(ctx, nil, graph.WithInitialValue(in, items)))
	return err
}
