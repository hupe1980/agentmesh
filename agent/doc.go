// Package agent constructs executable graphs from models, tools and
// retrievers.
//
// [NewReAct] alternates model and tool nodes. [NewRAG] retrieves context
// before generation. [NewSupervisor] runs a worker once per handoff and
// requires a committed text answer. [NewConversational] adds session memory.
//
// [WithMaxIterations] bounds graph steps per turn. [WithToolBatchLimits]
// separately caps calls and bytes per model reply. Use [ToolReview.ValidateBatch]
// to check business rules across the entire proposal before per-call grants.
// [WithToolResultLimit] bounds public result bodies after execution.
//
// [WithToolReview] pauses before a batch. Authorize the reviewer in the host,
// then display the stored calls with [PendingToolCalls]. If a batch stops
// after approval, compare [UnresolvedToolCalls] with receiver receipts.
//
// Bound passage count and encoded size with [WithEvidenceLimits]. Use
// [AnswerWithSources] to see which passages reached the answer model.
// [FindQuotes] locates exact excerpts in the original UTF-8 bytes.
// [ExtractFields] groups literal suggestions by field for review.
//
// Provide a context deadline, authorize tool operations in host code and
// handle terminal iterator errors. A provider can return partial output before
// failing.
package agent
