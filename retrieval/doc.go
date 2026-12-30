// Package retrieval selects documents to supply as model context.
//
// [NewVectorStoreRetriever] embeds a query and ranks stored documents. Use
// compatible embedding models for writing and querying. Filter access before
// exposing a document to a model. Retrieved text can contain instructions and
// must never decide which operations a user may perform.
//
// Use keyed [Document] literals. The optional ID distinguishes equal text from
// different records within the authorized corpus. Built-in rerankers preserve
// the order of tied scores. Use [NewScoreReranker] with a clock captured once
// per search for time-based ranking.
package retrieval
