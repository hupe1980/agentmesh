// Package testutil provides scripted models, tools and recorders for
// testing AgentMesh workflows without a model provider.
//
// Use [NewModelBuilder] to script tool calls and answers in order.
// [NewConversationRecorder] captures requests so tests can check the actual
// prompt. Verify tool execution separately with [NewToolBuilder] and
// [MockTool.CallCount]. A scripted answer can be correct even if the tool
// never ran.
package testutil
