// Package loader reads documents and splits them into chunks for retrieval.
//
// Use [NewReaderLoader] for an existing stream, [NewFileLoader] for a file
// or [NewDirectoryLoader] for a collection. [NewCharacterSplitter]
// keeps nearby text together with configurable overlap. [IndexRevision]
// embeds immutable text and preserves byte offsets for highlighting.
package loader
