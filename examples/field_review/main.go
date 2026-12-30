// Command field_review displays candidate clauses without choosing between them.
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
)

func review(ctx context.Context, docs []retrieval.Document, fields []agent.Field, reply string) error {
	model := testutil.NewModelBuilder().WithResponse(reply).Build()
	rows, err := agent.ExtractFields(ctx, model, docs, fields)
	if err != nil {
		return err
	}
	for _, row := range rows {
		fmt.Printf("%s\n", row.Key)
		if len(row.Matches) == 0 {
			fmt.Println("  No suggestion")
		}
		for _, q := range row.Matches {
			fmt.Printf("  %s [%d,%d) %q\n", q.Source.ID, q.Start, q.End, q.Text)
		}
	}
	return nil
}

func main() {
	ctx := context.Background()
	policy := []retrieval.Document{{ID: "R2", PageContent: "By mail within 14 days. In store within 30 days."}}
	fields := []agent.Field{{Key: "mail", Description: "Postal return window"}, {Key: "store", Description: "In-store return window"}, {Key: "fee", Description: "Restocking fee"}}
	if err := review(ctx, policy, fields, `[{"field":1,"source":1,"quote":"By mail within 14 days."},{"field":2,"source":1,"quote":"In store within 30 days."}]`); err != nil {
		log.Fatal(err)
	}

	offers := []retrieval.Document{{ID: "June", PageContent: "EUR. Dispatch in 5 business days."}, {ID: "July", PageContent: "EUR. Dispatch in 7 business days."}}
	fields = []agent.Field{{Key: "currency", Description: "Currency"}, {Key: "dispatch", Description: "Dispatch lead time"}, {Key: "fee", Description: "Cancellation fee"}}
	if err := review(ctx, offers, fields, `[{"field":1,"source":1,"quote":"EUR"},{"field":1,"source":2,"quote":"EUR"},{"field":2,"source":2,"quote":"7 business days"},{"field":2,"source":1,"quote":"5 business days"}]`); err != nil {
		log.Fatal(err)
	}
}
