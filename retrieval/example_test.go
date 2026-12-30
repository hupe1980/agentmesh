package retrieval_test

import (
	"context"
	"fmt"
	"time"

	"github.com/hupe1980/agentmesh/retrieval"
)

func ExampleNewScoreReranker() {
	// Capture the clock once per search. Subtract a daily penalty so aging
	// also lowers the rank of documents with negative scores.
	now := time.Date(2026, 3, 10, 12, 0, 0, 0, time.UTC)
	ranker := retrieval.NewScoreReranker(func(_ context.Context, _ string, d retrieval.Document) (float64, error) {
		stamp, _ := d.Metadata["published"].(string)
		published, err := time.Parse(time.RFC3339, stamp)
		if err != nil {
			return 0, fmt.Errorf("invalid publication date")
		}
		days := max(0, now.Sub(published).Hours()/24)
		return d.Score - 0.02*days, nil
	})
	docs, err := ranker.Rerank(context.Background(), "news", []retrieval.Document{
		{ID: "older", Score: 0.9, Metadata: map[string]any{"published": "2026-03-01T12:00:00Z"}},
		{ID: "newer", Score: 0.8, Metadata: map[string]any{"published": "2026-03-10T12:00:00Z"}},
	})
	if err != nil {
		fmt.Println(err)
		return
	}
	fmt.Println(docs[0].ID)
	// Output: newer
}
