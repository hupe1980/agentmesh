// Command compare_policies writes a self-contained, interactive policy comparison.
package main

import (
	"context"
	"log"
	"os"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
)

type line struct {
	Label, Kind string
	Age         int
}

var order = []line{{"Blue hat", "hat", 10}, {"Red hat", "hat", 21}, {"Belt", "belt", 21}}

type rule struct {
	Wording string
	Days    int
}

type policy struct {
	ID, Body, Reply string
	Mail, Store     rule
}

// Only the application sets the limits. The scripted model locates text.
var revisions = []policy{
	{
		ID: "R1", Body: "Hats · By mail or in store within 30 days.",
		Reply: `[{"source":1,"quote":"By mail or in store within 30 days."}]`,
		Mail:  rule{"By mail or in store within 30 days.", 30},
		Store: rule{"By mail or in store within 30 days.", 30},
	},
	{
		ID: "R2", Body: "Hats · By mail within 14 days. In store within 30 days.",
		Reply: `[{"source":1,"quote":"By mail within 14 days."},{"source":1,"quote":"In store within 30 days."}]`,
		Mail:  rule{"By mail within 14 days.", 14},
		Store: rule{"In store within 30 days.", 30},
	},
}

func selectQuotes(ctx context.Context, p policy) ([]agent.Quote, error) {
	search := retrieval.RetrieverFunc(func(context.Context, string) ([]retrieval.Document, error) {
		return []retrieval.Document{{ID: p.ID, PageContent: p.Body}}, nil
	})
	model := testutil.NewModelBuilder().WithResponse(p.Reply).Build()
	return agent.FindQuotes(ctx, model, search, "Which return windows apply to hats?")
}

func main() {
	p, err := compare(context.Background(), order, selectQuotes)
	if err != nil {
		log.Fatal(err)
	}
	b, err := render(p)
	if err != nil {
		log.Fatal(err)
	}
	if _, err = os.Stdout.Write(b); err != nil {
		log.Fatal(err)
	}
}
