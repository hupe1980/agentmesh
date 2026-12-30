// Package retrieval selects documents to supply as model context.
//
// [NewVectorStoreRetriever] embeds a query and ranks stored documents. Use
// compatible embedding models for writing and querying. Filter access before
// exposing a document to a model. Retrieved text can contain instructions and
// must never decide which operations a user may perform.
package retrieval
