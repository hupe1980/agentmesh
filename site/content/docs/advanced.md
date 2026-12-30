+++
title = "Advanced patterns"
description = "Use explicit state for joins, external effects and child workflows."
weight = 160
[extra]
group = "Runtime"
example = "subgraph"
+++

## Unequal branches

If two paths have different lengths, a shared destination can run in multiple
rounds. Record branch outputs under distinct keys and check readiness before
performing a final action. Avoid repeatedly sending a polling message. A later
branch can activate the join when it finishes.

## Subgraphs

Map parent input to the child, run it to completion, then map its last output
back into a declared parent key. Pass a successor to `graph.Subgraph` when the
parent must continue. See [subgraph](https://github.com/hupe1980/agentmesh/blob/v0.2.0/examples/subgraph/main.go).

## Review and effects

Split preparation, review and execution. Save a stable operation ID with the
prepared request. Authorize the exact request under a single-writer lock and
send that ID to the downstream system on every attempt. Keep human decisions
out of model-controlled text.
