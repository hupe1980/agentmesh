// Command document_loader reopens an indexed revision and highlights a clause.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"

	"github.com/hupe1980/agentmesh/agent"
	"github.com/hupe1980/agentmesh/embedding"
	"github.com/hupe1980/agentmesh/loader"
	"github.com/hupe1980/agentmesh/retrieval"
	"github.com/hupe1980/agentmesh/testutil"
	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
)

func main() {
	dir, err := os.MkdirTemp("", "agentmesh-revision-")
	if err != nil {
		log.Fatal(err)
	}
	err = run(context.Background(), dir)
	if err = errors.Join(err, os.RemoveAll(dir)); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, dir string) error {
	const intro = "Shoe orders · Bring your original receipt for exchanges.\n"
	const clause = "Hats · By mail within 14 days. In store within 30 days."
	docs, err := loader.NewReaderLoader(strings.NewReader(intro + clause)).Load(ctx)
	if err != nil {
		return err
	}
	rev := loader.Revision{ID: "R2", Text: docs[0].Content}
	embed := embedding.NewSimpleEmbedder(32)
	opts := loader.IndexOptions{Namespace: "staging_1", ChunkBytes: 64, BatchSize: 16}
	store, err := vecgo.Open(ctx, dir, embed.Dimensions())
	if err != nil {
		return err
	}
	parts, err := loader.IndexRevision(ctx, vectorstore.NewEmbeddingStore(store, embed), rev, opts)
	if err = errors.Join(err, store.Close()); err != nil {
		return err
	}

	store, err = vecgo.Open(ctx, dir, embed.Dimensions())
	if err != nil {
		return err
	}
	defer store.Close()
	rows, err := store.ScanNamespace(ctx, opts.Namespace)
	if err != nil {
		return err
	}
	manifest, err := verify(rev.Text, parts, rows)
	if err != nil {
		return err
	}

	// Only this local reader can access the new scope. The deterministic
	// test embedder uses the exact second passage as the search query.
	active := retrieval.NewVectorStoreRetriever(store, embed, retrieval.WithNamespace(opts.Namespace), retrieval.WithK(1))
	model := testutil.NewModelBuilder().WithResponse(`[{"source":1,"quote":"By mail within 14 days."}]`).Build()
	quotes, err := agent.FindQuotes(ctx, model, active, clause)
	if err != nil {
		return err
	}
	for _, q := range quotes {
		p, ok := manifest[q.Source.ID]
		if !ok || q.Start < 0 || q.Start >= q.End || q.End > p.End-p.Start {
			return errors.New("unknown passage or range")
		}
		start, end := p.Start+q.Start, p.Start+q.End
		if rev.Text[start:end] != q.Text {
			return errors.New("source changed")
		}
		fmt.Printf("%s [%d,%d) %q\n", rev.ID, start, end, rev.Text[start:end])
	}
	if len(quotes) != 1 {
		return errors.New("expected a single clause")
	}
	return nil
}

// Check the entire new namespace against the host's immutable source.
func verify(text string, parts []loader.Passage, docs []vectorstore.Document) (map[string]loader.Passage, error) {
	if len(parts) == 0 || len(parts) != len(docs) {
		return nil, errors.New("incomplete revision")
	}
	indexed := make(map[string]string, len(docs))
	for _, d := range docs {
		indexed[d.ID] = d.Content
	}
	manifest := make(map[string]loader.Passage, len(parts))
	for _, p := range parts {
		if p.Start < 0 || p.Start >= p.End || p.End > len(text) || indexed[p.ID] != text[p.Start:p.End] {
			return nil, errors.New("stale or missing passage")
		}
		delete(indexed, p.ID)
		manifest[p.ID] = p
	}
	return manifest, nil
}
