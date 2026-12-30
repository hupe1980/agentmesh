// Package langchaingo adapts a LangChainGo tool for use with AgentMesh.
//
// Pass an existing tool to [NewTool], check the error and register the
// adapter with agent.WithTools. The adapter exposes the original string
// input through [ToolArgs]. Override the public name or description with
// [WithName] or [WithDescription].
package langchaingo
