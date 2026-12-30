+++
title = "Model providers"
description = "Choose a model by its capabilities and consume the same response iterator across adapters."
weight = 50
[extra]
group = "Build agents"
example = "basic_agent"
+++

## Start with a model

[The offline example](@/docs/getting-started.md) uses `testutil.NewModelBuilder`.
To use the OpenAI adapter, configure the host's `OPENAI_API_KEY` and replace
the scripted model with `openai.NewModel()` from `github.com/hupe1980/agentmesh/model/openai`.

| Package under `model/` | Connection |
| --- | --- |
| `openai`, `anthropic`, `gemini` | Direct provider APIs |
| `amazonbedrock` | AWS Bedrock |
| `ollama` | An Ollama endpoint |
| `langchaingo` | An existing LangChainGo model |

Treat provider credentials and endpoint configuration as host settings. Pin a
model supported by your account and check its configured capabilities.

## Inspect capabilities

`mdl.Capabilities()` reports support for streaming, tools and structured output.
A schema alone cannot force an arbitrary model to produce valid JSON.
Use the validation policy and handle invalid output before performing any effect.

The OpenAI, Anthropic, Gemini and Ollama adapters accept text and tool
messages. A file attachment returns an error. For a local Ollama server, use
`ollama.NewModel(ollama.WithModel("llama3.2"))` with that model installed.
`OLLAMA_HOST` or `ollama.WithBaseURL` selects the server.

## Handle responses

`mdl.Generate(ctx, req)` returns an iterator of response and error pairs.
Inspect `Response.Partial` before storing a reply. The final response may carry
usage and finish information. Provider fields are optional. [Streaming](@/docs/streaming.md)
explains how the model node forwards partial output to the graph consumer.

### How do I detect an incomplete response?

Treat streaming text as a preview. Discard it on failure. Built-in adapters
require a completed provider response before forwarding tool calls. For
example, OpenAI needs `tool_calls` and Anthropic needs `tool_use`. A valid
JSON argument list alone cannot establish that the group is complete.
Ollama and the LangChainGo bridge can accept missing reasons for text only.

Use `errors.As` with `*model.IncompleteResponseError` to distinguish limits,
filtering, incomplete data and unsupported endings. It also matches
`model.ErrNoResponse`. Default retry middleware stops on this error.
Adjust the request or ask for a new answer. Custom models must enforce
their own provider's completion rules before yielding a final response.
