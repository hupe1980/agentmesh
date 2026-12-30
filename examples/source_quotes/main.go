// Package main renders an exact excerpt from a local Vecgo passage as escaped HTML.
package main

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log"
	"os"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
)

func main() {
	dir, err := os.MkdirTemp("", "agentmesh-quotes-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(dir)
	text, err := answer(context.Background(), dir)
	if err != nil {
		log.Print(err)
		return
	}
	fmt.Println(text)
}

func answer(ctx context.Context, dir string) (string, error) {
	const scope = "shop"
	const body = "Allow five business days for refunds & credits."
	const question = "How long do refunds take?"
	store, err := vecgo.Open(ctx, dir, 32)
	if err != nil {
		return "", err
	}
	defer func() { _ = store.Close() }()
	embed := embedding.NewSimpleEmbedder(32)
	v, err := embed.Embed(ctx, body)
	if err != nil {
		return "", err
	}
	docs := []vectorstore.Document{{ID: "refunds-v2", Content: body, Embedding: v}}
	if err := store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = scope }); err != nil {
		return "", err
	}
	search := retrieval.NewVectorStoreRetriever(store, embed, retrieval.WithNamespace(scope))
	mdl := testutil.NewModelBuilder().WithResponse(`[{"source":1,"quote":"five business days"}]`).Build()
	quotes, err := agent.FindQuotes(ctx, mdl, search, question)
	if err != nil {
		return "", err
	}
	if len(quotes) == 0 {
		return "No matching evidence.", nil
	}
	q := quotes[0]
	// This local user can read one immutable revision.
	if q.Source.ID != "refunds-v2" || q.End > len(body) || body[q.Start:q.End] != q.Text {
		return "", errors.New("unknown source revision")
	}
	return "Refund policy · " + html.EscapeString(body[:q.Start]) + "<mark>" + html.EscapeString(q.Text) + "</mark>" + html.EscapeString(body[q.End:]), nil
}
