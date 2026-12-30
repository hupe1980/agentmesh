package loader

import (
	"context"
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/hupe1980/agentmesh/internal/validate"
	"github.com/hupe1980/agentmesh/vectorstore"
)

// Revision binds an opaque ID to immutable UTF-8 bytes. Assign a new ID
// whenever the text changes, including changes to whitespace.
type Revision struct {
	ID   string
	Text string
}

// IndexOptions bounds one staged cosine index. Namespace must be a new,
// private scope. ChunkBytes is 64–16384 and BatchSize is 1–128.
type IndexOptions struct {
	Namespace             string
	ChunkBytes, BatchSize int
}

// Passage identifies the exact slice rev.Text[Start:End] stored as ID.
type Passage struct {
	ID         string
	Start, End int
}

var indexName = regexp.MustCompile("^[A-Za-z0-9_-]+$")

// IndexRevision embeds and writes one revision in source order. The ID and
// namespace use ASCII letters, digits, underscores and hyphens (96 and 128
// bytes respectively). Text is limited to 4 MiB and 4096 windows.
//
// Failed writes can leave a partial index. Keep it private and retry in a
// fresh namespace. Verify the returned mapping before publishing it.
func IndexRevision(ctx context.Context, dst *vectorstore.EmbeddingStore, rev Revision, opts IndexOptions) ([]Passage, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if dst == nil || validate.NotNil(dst.Embedder(), "embedder") != nil || validate.NotNil(dst.Store(), "store") != nil {
		return nil, errors.New("loader: index requires a store and embedder")
	}
	width := dst.Embedder().Dimensions()
	if width <= 0 || opts.BatchSize < 1 || opts.BatchSize > 128 || len(opts.Namespace) > 128 || !indexName.MatchString(opts.Namespace) {
		return nil, errors.New("loader: invalid index namespace, batch size or dimensions")
	}
	passages, err := partition(ctx, rev, opts.ChunkBytes)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(passages); i += opts.BatchSize {
		if err = ctx.Err(); err != nil {
			return nil, err
		}
		batch := passages[i:min(i+opts.BatchSize, len(passages))]
		if err = writeBatch(ctx, dst, opts.Namespace, rev.Text, batch, width); err != nil {
			return nil, fmt.Errorf("loader: batch %d: %w", i/opts.BatchSize+1, err)
		}
	}
	return passages, nil
}

func partition(ctx context.Context, rev Revision, size int) ([]Passage, error) {
	if size < 64 || size > 16384 || len(rev.ID) > 96 || !indexName.MatchString(rev.ID) {
		return nil, errors.New("loader: invalid revision ID or chunk size")
	}
	text := rev.Text
	if len(text) > 4<<20 || !utf8.ValidString(text) || strings.TrimSpace(text) == "" {
		return nil, errors.New("loader: expected nonblank UTF-8 text up to 4 MiB")
	}
	var passages []Passage
	for start, count := 0, 0; start < len(text); count++ {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if count >= 4096 {
			return nil, errors.New("loader: revision exceeds 4096 windows")
		}
		end := min(start+size, len(text))
		if end < len(text) {
			for !utf8.RuneStart(text[end]) {
				end--
			}
			if last := strings.LastIndexByte(text[start:end], '\n'); last >= (end-start)/2 {
				end = start + last + 1
			}
		}
		if strings.TrimSpace(text[start:end]) != "" {
			id := fmt.Sprintf("%s.%d.%d", rev.ID, start, end)
			passages = append(passages, Passage{ID: id, Start: start, End: end})
		}
		start = end
	}
	return passages, nil
}

func writeBatch(ctx context.Context, dst *vectorstore.EmbeddingStore, namespace, body string, parts []Passage, width int) error {
	texts := make([]string, len(parts))
	for i, p := range parts {
		texts[i] = body[p.Start:p.End]
	}
	vectors, err := dst.Embedder().EmbedBatch(ctx, texts)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil || len(vectors) != len(parts) {
		return errors.New("embedding failed or incomplete")
	}
	docs := make([]vectorstore.Document, len(parts))
	for i, p := range parts {
		if !cosineVector(vectors[i], width) {
			return fmt.Errorf("invalid embedding at position %d", i+1)
		}
		docs[i] = vectorstore.Document{ID: p.ID, Content: body[p.Start:p.End], Embedding: vectors[i]}
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	err = dst.Store().Add(ctx, docs, func(o *vectorstore.AddOptions) { o.Namespace = namespace })
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		return errors.New("storage failed")
	}
	return nil
}

func cosineVector(v []float32, width int) bool {
	if len(v) != width {
		return false
	}
	nonzero := false
	for _, x := range v {
		if math.IsNaN(float64(x)) || math.IsInf(float64(x), 0) {
			return false
		}
		nonzero = nonzero || x != 0
	}
	return nonzero
}
