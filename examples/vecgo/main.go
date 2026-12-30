// Run this example with go run ./examples/vecgo. It needs no model or server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"

	"github.com/hupe1980/agentmesh/vectorstore"
	"github.com/hupe1980/agentmesh/vectorstore/vecgo"
)

func main() {
	if err := run(); err != nil {
		log.Fatal(err)
	}
}

func run() error {
	dir, err := os.MkdirTemp("", "agentmesh-vecgo-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	hit, err := passage(context.Background(), dir)
	if err != nil {
		return err
	}
	fmt.Printf("%s (%.2f) %s\n", hit.ID, hit.Score, hit.Content)
	return nil
}

func passage(ctx context.Context, dir string) (vectorstore.Document, error) {
	store, err := vecgo.Open(ctx, dir, 2)
	if err != nil {
		return vectorstore.Document{}, err
	}
	// The application determines the namespace. Real applications use
	// the same embedding model for documents and queries.
	docs := []vectorstore.Document{
		{ID: "guide-7", Content: "Commit before reporting success.", Embedding: []float32{3, 4}, Metadata: vectorstore.Metadata{"topic": "storage"}},
		{ID: "guide-8", Content: "Use fixed inputs in tests.", Embedding: []float32{1, 0}, Metadata: vectorstore.Metadata{"topic": "testing"}},
	}
	err = store.Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = "guides" })
	if err = errors.Join(err, store.Close()); err != nil {
		return vectorstore.Document{}, err
	}

	store, err = vecgo.Open(ctx, dir, 2)
	if err != nil {
		return vectorstore.Document{}, err
	}
	hits, err := store.Search(ctx, []float32{1, 0}, vectorstore.SearchOptions{
		Namespace: "guides", K: 1, Filter: vectorstore.Eq("topic", "storage"),
	})
	if err = errors.Join(err, store.Close()); err != nil {
		return vectorstore.Document{}, err
	}
	if len(hits) != 1 {
		return vectorstore.Document{}, fmt.Errorf("expected a single passage, got %d", len(hits))
	}
	return hits[0], nil
}
