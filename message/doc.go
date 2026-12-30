// Package message defines conversation messages and their content parts.
//
// Use [NewHumanMessageFromText] for a prompt. An [AIMessage] may include
// [ToolCall] values. Each call carries JSON arguments and an ID. Return its
// result with [NewToolMessage] using that same ID.
//
// [Message.Parts] returns a copy. Model adapters support different subsets of
// the part types. Use [MarshalMessage] and [UnmarshalMessage] to preserve part
// kinds across JSON storage. Untyped numbers decode as json.Number.
package message
