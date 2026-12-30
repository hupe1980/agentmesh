package loader

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCharacterSplitter_Basic(t *testing.T) {
	t.Parallel()

	splitter := NewCharacterSplitter(50, 10)

	doc := Document{
		Content: "This is a test document.\n\nIt has multiple paragraphs.\n\nEach paragraph should be split appropriately.",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)

	// Verify metadata is preserved and enhanced
	for i, chunk := range chunks {
		require.Equal(t, "test", chunk.Source)
		require.Equal(t, int64(i), chunk.Metadata["chunk_index"])
		require.NotEmpty(t, chunk.Content)
	}
}

func TestCharacterSplitter_SmallDoc(t *testing.T) {
	t.Parallel()

	splitter := NewCharacterSplitter(1000, 100)

	doc := Document{
		Content: "Short document",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, "Short document", chunks[0].Content)
}

func TestCharacterSplitter_EmptyDoc(t *testing.T) {
	t.Parallel()

	splitter := NewCharacterSplitter(100, 10)

	doc := Document{
		Content: "",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.Empty(t, chunks)
}

func TestCharacterSplitter_SplitDocuments(t *testing.T) {
	t.Parallel()

	splitter := NewCharacterSplitter(50, 0)

	docs := []Document{
		{Content: "First document content", Source: "doc1"},
		{Content: "Second document content", Source: "doc2"},
	}

	chunks, err := splitter.SplitDocuments(docs)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
}

func TestCharacterSplitter_CustomSeparators(t *testing.T) {
	t.Parallel()

	splitter := NewCharacterSplitter(100, 0, WithSeparators([]string{".", " ", ""}))

	doc := Document{
		Content: "First sentence. Second sentence. Third sentence.",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
}

func TestTokenSplitter_Basic(t *testing.T) {
	t.Parallel()

	splitter := NewTokenSplitter(5, 2)

	doc := Document{
		Content: "one two three four five six seven eight nine ten",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)

	// First chunk should have 5 tokens
	tokens := splitter.TokenizerFunc(chunks[0].Content)
	require.Len(t, tokens, 5)
}

func TestTokenSplitter_SmallDoc(t *testing.T) {
	t.Parallel()

	splitter := NewTokenSplitter(100, 10)

	doc := Document{
		Content: "short text",
		Source:  "test",
	}

	chunks, err := splitter.Split(doc)
	require.NoError(t, err)
	require.Len(t, chunks, 1)
	require.Equal(t, "short text", chunks[0].Content)
}

func TestTokenSplitter_SplitDocuments(t *testing.T) {
	t.Parallel()

	splitter := NewTokenSplitter(3, 1)

	docs := []Document{
		{Content: "one two three four five", Source: "doc1"},
		{Content: "a b c d e", Source: "doc2"},
	}

	chunks, err := splitter.SplitDocuments(docs)
	require.NoError(t, err)
	require.NotEmpty(t, chunks)
}

func TestSplitterBoundaries(t *testing.T) {
	for _, s := range []Splitter{NewCharacterSplitter(4, 4), NewCharacterSplitter(0, 0), NewTokenSplitter(1, 1), NewTokenSplitter(-1, 0), NewTokenSplitter(3, -1)} {
		_, err := s.Split(NewDocument("One two three"))
		require.Error(t, err)
	}
	text := "a 🌙xyz.WXYZ! abc"
	parts, err := NewCharacterSplitter(5, 2).Split(NewDocument(text))
	require.NoError(t, err)
	var built []rune
	for i, p := range parts {
		runes := []rune(p.Content)
		require.LessOrEqual(t, len(runes), 5)
		if i > 0 {
			require.Equal(t, built[len(built)-2:], runes[:2])
			runes = runes[2:]
		}
		built = append(built, runes...)
	}
	require.Equal(t, text, string(built))
}
