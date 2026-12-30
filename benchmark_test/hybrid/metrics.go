package main

import (
	"errors"
	"slices"
)

type sample struct {
	P95NS int64
	QPS   float64
}

type outcome struct {
	Group, Gold int
	Ranks       []int
}

type result struct {
	Rows, Scope, Readers, Build  int
	Method, Status, Fingerprint  string
	BuildMS, ReopenUS, Disk, RSS int64
	Allocs                       float64
	Samples                      []sample
	Cases                        []outcome
}

type counts struct {
	Hit1, Hit5, Wins, Losses, Wins5, Losses5, Exposed int
	MRR                                               float64
	Answerable                                        int
}

func paired(a, b result) ([4]counts, error) {
	var out [4]counts
	if a.Fingerprint != b.Fingerprint || a.Rows != b.Rows || a.Readers != b.Readers || a.Scope != b.Scope || len(a.Cases) != len(b.Cases) {
		return out, errors.New("inconsistent fixtures")
	}
	for i, x := range a.Cases {
		y := b.Cases[i]
		if x.Gold != y.Gold || x.Group != y.Group || y.Group < 0 || y.Group >= len(out) {
			return out, errors.New("inconsistent judgments")
		}
		c := &out[y.Group]
		if y.Gold < 0 {
			if len(y.Ranks) > 0 {
				c.Exposed++
			}
			continue
		}
		c.Answerable++
		old, now := slices.Index(x.Ranks, x.Gold)+1, slices.Index(y.Ranks, y.Gold)+1
		if now > 0 {
			c.MRR += 1 / float64(now)
		}
		if now == 1 {
			c.Hit1++
			if old != 1 {
				c.Wins++
			}
		} else if old == 1 {
			c.Losses++
		}
		if now > 0 && now <= 5 {
			c.Hit5++
			if old == 0 || old > 5 {
				c.Wins5++
			}
		} else if old > 0 && old <= 5 {
			c.Losses5++
		}
	}
	for i := range out {
		if out[i].Answerable > 0 {
			out[i].MRR /= float64(out[i].Answerable)
		}
	}
	return out, nil
}
