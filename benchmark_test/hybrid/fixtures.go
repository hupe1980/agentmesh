// Package main compares local filtered rankings on deterministic synthetic data.
package main

import (
	"fmt"
	"math/rand/v2"

	"github.com/hupe1980/vecgo/metadata"
)

const dim = 128

// Pairs of clauses share a topic. Every twentieth row has a mismatched
// topic label. Gold comes from product identity alone.
func vector(id int) []float32 {
	rng := rand.New(rand.NewPCG(31, uint64(id+1)))
	v := make([]float32, dim)
	for i := range v {
		v[i] = rng.Float32() * .2
	}
	v[(id/2)%dim]++
	return v
}

func body(id int) string {
	topic := id / 2 % dim
	if id%20 == 19 {
		topic--
	}
	return fmt.Sprintf("product%d topic%d support%d", id, topic, id%17)
}

type query struct {
	Text        string
	Vector      []float32
	Gold, Group int
}

func questions(n, scope int) []query {
	// Reserve the first fifth of each eligible set for warmup only.
	qs := make([]query, 240)
	size := n / 100 * scope
	for i := range qs {
		j := (i % 40) % (size / 5)
		if i >= 40 {
			j = size/5 + ((i-40)*37)%(size-size/5)
		}
		id := j/scope*100 + j%scope
		g := i % 4
		q := query{Gold: id, Group: g, Vector: vector(id)}
		// Give paraphrases and misleading-code queries independent noise.
		noise := vector(n + i)
		for k := range q.Vector {
			q.Vector[k] += noise[k] * .35
		}
		switch g {
		case 0:
			q.Text = fmt.Sprintf("product%d", id)
			q.Vector = vector(id + 1)
		case 1:
			q.Text = "different wording"
		case 2:
			q.Text = fmt.Sprintf("product%d", (id+100)%n)
		case 3:
			q.Text = "unknown"
			q.Gold = -1
			q.Vector = vector(n + i)
		}
		qs[i] = q
	}
	return qs
}

func row(i int) metadata.Document {
	return metadata.Document{"bucket": metadata.Int(int64(i % 100)), "text": metadata.String(body(i))}
}
