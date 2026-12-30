package loader

import (
	"errors"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"
)

// Splitter splits documents into smaller chunks.
type Splitter interface {
	// Split divides a document into smaller chunks.
	Split(doc Document) ([]Document, error)

	// SplitDocuments splits multiple documents.
	SplitDocuments(docs []Document) ([]Document, error)
}

// CharacterSplitter takes exact UTF-8 slices. ChunkSize includes overlap,
// measured in runes. Prefer paragraph, line and word boundaries in that order.
type CharacterSplitter struct {
	ChunkSize, ChunkOverlap int
	Separators              []string
}

// SplitterOption customizes the boundary preferences.
type SplitterOption func(*CharacterSplitter)

// NewCharacterSplitter splits text into at most size runes per chunk.
// The overlap must be nonnegative and strictly smaller than size.
func NewCharacterSplitter(size, overlap int, opts ...SplitterOption) *CharacterSplitter {
	s := &CharacterSplitter{size, overlap, []string{"\n\n", "\n", " "}}
	for _, opt := range opts {
		opt(s)
	}
	return s
}

// WithSeparators prefers earlier entries. Separators stay in the text.
// Pass nil to use fixed rune windows.
func WithSeparators(separators []string) SplitterOption {
	return func(s *CharacterSplitter) { s.Separators = slices.Clone(separators) }
}

func validWindow(size, overlap int) bool { return size > 0 && overlap >= 0 && overlap < size }

// Split returns nonblank chunks without reconstructing the source text.
func (s *CharacterSplitter) Split(doc Document) ([]Document, error) {
	if !validWindow(s.ChunkSize, s.ChunkOverlap) || !utf8.ValidString(doc.Content) {
		return nil, errors.New("loader: invalid character window or text")
	}
	for _, sep := range s.Separators {
		if !utf8.ValidString(sep) {
			return nil, errors.New("loader: invalid separator")
		}
	}
	var docs []Document
	for text := doc.Content; text != ""; {
		end := s.boundary(text)
		chunk := text[:end]
		if strings.TrimSpace(chunk) != "" {
			part := doc.WithMetadata("chunk_index", int64(len(docs)))
			part.Content = chunk
			docs = append(docs, part)
		}
		if end == len(text) {
			break
		}
		for range s.ChunkOverlap {
			_, width := utf8.DecodeLastRuneInString(text[:end])
			end -= width
		}
		text = text[end:]
	}
	for _, part := range docs {
		part.Metadata["chunk_count"] = int64(len(docs))
	}
	return docs, nil
}

// Only take a soft break when it leaves new text after removing overlap.
func (s *CharacterSplitter) boundary(text string) int {
	count, minimum := 0, 0
	for i := range text {
		if count == max(s.ChunkOverlap, s.ChunkSize/2) {
			minimum = i
		}
		if count == s.ChunkSize {
			for _, sep := range s.Separators {
				if sep == "" {
					break
				}
				if last := strings.LastIndex(text[:i], sep); last >= 0 && last+len(sep) > minimum {
					return last + len(sep)
				}
			}
			return i
		}
		count++
	}
	return len(text)
}

// SplitDocuments splits each source independently.
func (s *CharacterSplitter) SplitDocuments(docs []Document) ([]Document, error) {
	return splitDocuments(s, docs)
}

// TokenSplitter splits text by token count.
// Useful for ensuring chunks fit within model context windows.
type TokenSplitter struct {
	// ChunkSize is the maximum number of tokens per chunk.
	ChunkSize int

	// ChunkOverlap is the number of tokens to overlap.
	ChunkOverlap int

	// TokenizerFunc converts text to tokens.
	TokenizerFunc func(string) []string

	// DetokenizerFunc converts tokens back to text.
	DetokenizerFunc func([]string) string
}

// NewTokenSplitter creates a token-based splitter.
// Uses a simple whitespace tokenizer by default.
func NewTokenSplitter(chunkSize, chunkOverlap int) *TokenSplitter {
	return &TokenSplitter{
		ChunkSize:     chunkSize,
		ChunkOverlap:  chunkOverlap,
		TokenizerFunc: strings.Fields,
		DetokenizerFunc: func(tokens []string) string {
			return strings.Join(tokens, " ")
		},
	}
}

// Split splits a document by token count.
func (s *TokenSplitter) Split(doc Document) ([]Document, error) {
	if !validWindow(s.ChunkSize, s.ChunkOverlap) || s.TokenizerFunc == nil || s.DetokenizerFunc == nil {
		return nil, errors.New("loader: invalid token window or tokenizer")
	}
	tokens := s.TokenizerFunc(doc.Content)

	var docs []Document
	chunkIndex := 0

	for i := 0; i < len(tokens); {
		start := i
		end := i + min(s.ChunkSize, len(tokens)-i)
		i = end - s.ChunkOverlap
		if end == len(tokens) {
			i = end
		}

		chunk := s.DetokenizerFunc(tokens[start:end])
		if strings.TrimSpace(chunk) == "" {
			continue
		}

		meta := make(map[string]any, len(doc.Metadata)+3)
		maps.Copy(meta, doc.Metadata)
		meta["chunk_index"] = int64(chunkIndex)
		meta["start_token"] = int64(start)
		meta["end_token"] = int64(end)

		docs = append(docs, Document{
			Content:  chunk,
			Metadata: meta,
			Source:   doc.Source,
		})
		chunkIndex++
	}

	return docs, nil
}

// SplitDocuments splits multiple documents.
func (s *TokenSplitter) SplitDocuments(docs []Document) ([]Document, error) {
	return splitDocuments(s, docs)
}

func splitDocuments(s Splitter, docs []Document) ([]Document, error) {
	var result []Document
	for _, doc := range docs {
		chunks, err := s.Split(doc)
		if err != nil {
			return nil, err
		}
		result = append(result, chunks...)
	}
	return result, nil
}
