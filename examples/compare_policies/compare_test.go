package main

import (
	"context"
	"testing"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/stretchr/testify/require"
)

func TestPolicyBinding(t *testing.T) {
	for _, age := range []int{-1, 0, 14, 15, 21, 30, 31, 36501} {
		p, err := compare(t.Context(), []line{{"Hat", "hat", age}}, selectQuotes)
		require.NoError(t, err)
		require.Equal(t, age > 14 && age <= 30, p.Ask)
		require.Equal(t, p.Ask, p.Mail.Rows[0].Changed)
	}
	for _, reason := range []string{"stale", "missing", "wrong range", "unrelated", "conflict"} {
		t.Run(reason, func(t *testing.T) {
			pick := func(ctx context.Context, p policy) ([]agent.Quote, error) {
				qs, err := selectQuotes(ctx, p)
				if err != nil || p.ID != "R2" {
					return qs, err
				}
				switch reason {
				case "stale":
					qs[0].Source.ID = "R1"
				case "missing":
					qs = qs[1:]
				case "wrong range":
					qs[0].End++
				case "unrelated":
					qs[0].Text = "something else"
				case "conflict":
					qs = append(qs, qs[0])
				}
				return qs, nil
			}
			p, err := compare(t.Context(), order, pick)
			require.NoError(t, err)
			require.False(t, p.Mail.Rows[1].Changed)
			require.Contains(t, p.Mail.Rows[1].Reason, "R2")
			require.Equal(t, "Eligible", p.Store.Rows[1].After)
			require.Equal(t, "No rule", p.Store.Rows[2].After)
		})
	}
}
