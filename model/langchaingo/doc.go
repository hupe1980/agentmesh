// Package langchaingo provides an adapter for using LangChainGo
// (github.com/tmc/langchaingo) models within AgentMesh workflows.
//
// Each call returns one final reply from GenerateContent. The adapter reports
// Streaming as false. Check errors from both constructors and the response
// iterator before using the reply.
package langchaingo
