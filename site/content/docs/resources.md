+++
title = "Go examples"
description = "Run complete Go examples for tool calls, review, conversation memory and vector search. Start locally with a scripted model."
weight = 210
[extra]
group = "Operations"
example = "quickstart"
+++

## Offline programs

Run `go run github.com/hupe1980/agentmesh/examples/quickstart@v0.2.0`.
Substitute any example name below for `quickstart`.


- [reviewed_tools](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/reviewed_tools/main.go) — inspect a batch before printing a label
- [vecgo](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/vecgo/main.go) — reopen a local vector index and filter a search
- [quickstart](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/quickstart/main.go) — a scripted model with a typed Go tool
- [human_approval](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/human_approval/main.go) — a decision before execution
- [human_pause](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/human_pause/main.go) — an input value supplied on resume
- [parallel_tasks](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/parallel_tasks/main.go) — two parallel branches with a join
- [subgraph](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/subgraph/main.go) — two child workflows
- [checkpointing](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/checkpointing/main.go) — an explicit saved frontier
- [conversational_agent](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/conversational_agent/main.go) — separate histories for two sessions
- [middleware](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/middleware/main.go) — count model calls across cache scopes
- [time_travel](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/time_travel/main.go) — history inspection

## Integrations

- [OpenAI agent](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/basic_agent/)
- [Structured output](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/structured_output/)
- [Retrieval](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/basic_rag/)
- [Model Context Protocol](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/mcp_tools/)
- [Agent-to-agent communication](https://github.com/hupe1980/agentmesh/tree/v0.2.0/examples/a2a_integration/)

## Reference

[Go API](https://pkg.go.dev/github.com/hupe1980/agentmesh) ·
[Repository](https://github.com/hupe1980/agentmesh) ·
[Issue tracker](https://github.com/hupe1980/agentmesh/issues)
