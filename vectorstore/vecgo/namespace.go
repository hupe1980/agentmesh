package vecgo

import (
	"context"
	"fmt"

	"github.com/hupe1980/agentmesh/vectorstore"
	native "github.com/hupe1980/vecgo"
)

// ScanNamespace returns all current documents in one namespace, without
// embeddings. Each result owns its metadata. Callers choose the ordering.
func (s *Store) ScanNamespace(ctx context.Context, namespace string) ([]vectorstore.Document, error) {
	if err := s.acquire(ctx, 1); err != nil {
		return nil, err
	}
	defer s.gate.Release(1)
	var docs []vectorstore.Document
	err := s.walkNamespace(ctx, namespace, true, func(_ native.ID, doc vectorstore.Document) {
		docs = append(docs, doc)
	})
	if err != nil {
		return nil, err
	}
	return docs, nil
}

// ClearNamespace logically removes all current documents in one namespace.
// Historical data may remain on disk. A failed publication can remove a
// subset of the documents. Reopen after ErrRecoveryRequired and retry.
func (s *Store) ClearNamespace(ctx context.Context, namespace string) error {
	if err := s.acquire(ctx, exclusive); err != nil {
		return err
	}
	defer s.gate.Release(exclusive)
	var ids []native.ID
	err := s.walkNamespace(ctx, namespace, false, func(id native.ID, _ vectorstore.Document) {
		ids = append(ids, id)
	})
	if err != nil || len(ids) == 0 {
		return err
	}
	if err := s.publish(ctx, ids); err != nil {
		return err
	}
	for k := range s.rows {
		if k.namespace == namespace {
			delete(s.rows, k)
		}
	}
	return nil
}

// The caller holds the adapter gate for this entire scan. Keep the visitor
// internal. Both reads and deletes check scope and the published revision.
func (s *Store) walkNamespace(ctx context.Context, namespace string, body bool, visit func(native.ID, vectorstore.Document)) error {
	filter, err := filters(namespace, nil)
	if err != nil {
		return err
	}
	fields := []native.Field{native.MetadataField}
	if body {
		fields = append(fields, native.PayloadField)
	}
	// A short or repeated scan must never turn a partial result into a
	// successful clear. Reconcile against the published logical keys.
	seen := make(map[string]bool)
	for row, err := range s.db.Scan(ctx, native.WithScanFilter(filter), native.WithScanFields(fields...)) {
		if err != nil {
			return fmt.Errorf("scan vecgo namespace: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return err
		}
		if row == nil {
			return fmt.Errorf("%w: missing namespace record", ErrInvalidIndex)
		}
		k, rev, doc, err := decode(row.Metadata)
		if err != nil {
			return err
		}
		if k.namespace != namespace || seen[k.id] || s.rows[k] != (version{row.ID, rev}) {
			return fmt.Errorf("%w: unexpected namespace record", ErrInvalidIndex)
		}
		seen[k.id] = true
		doc.Content = string(row.Payload)
		visit(row.ID, doc)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	for k := range s.rows {
		if k.namespace == namespace && !seen[k.id] {
			return fmt.Errorf("%w: incomplete namespace scan", ErrInvalidIndex)
		}
	}
	return ctx.Err()
}
