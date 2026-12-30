+++
title = "Agent communication"
description = "Expose a graph through the Agent2Agent protocol, or delegate a bounded task to another service."
weight = 170
[extra]
group = "Runtime"
example = "a2a_integration"
+++

## Follow a request

The [server](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/a2a_integration/server/main.go) creates a
ReAct graph and adapts it with `a2a.NewExecutor(compiled)`. An A2A request
handler translates protocol messages to graph input. The [client](https://github.com/hupe1980/agentmesh/blob/v0.1.0/examples/a2a_integration/client/main.go)
loads an agent card and submits a request over gRPC.

## Try it locally

Run `go run ./examples/a2a_integration/server` with provider credentials and
`go run ./examples/a2a_integration/client` in a second terminal. The demo uses
an insecure local transport. Use authenticated, encrypted connections for
traffic between hosts. Verify which remote agents can receive each message.

## Handle an uncertain outcome

A client timeout can occur after a remote action finishes. Record a correlation
ID and query the remote task before repeating an action. Authorize incoming
operations at the receiving service and treat returned text as untrusted.
