// Package amazonbedrock adapts Amazon Bedrock Converse and ConverseStream
// to the AgentMesh model interface.
//
// Create a Bedrock Runtime client with the AWS SDK for Go and pass it to
// [NewModel]. Use [WithModelID] to select a model or inference profile
// available to the caller in the configured region. Tool and streaming
// support depend on the selected model.
package amazonbedrock
