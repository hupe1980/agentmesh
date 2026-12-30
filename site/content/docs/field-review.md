+++
title = "Extract fields with sources"
description = "Use Go to extract candidate values from documents, display exact source ranges, compare conflicting clauses and leave missing fields unresolved."
weight = 45
[extra]
group = "Build agents"
example = "field_review"
+++

`agent.ExtractFields` returns a row of exact excerpts for each requested field. Use it when a person needs to check where a suggested value came from. For a calculated value or a generated object, use [structured output](@/docs/agents.md#return-a-structured-answer).

## Try a policy comparison

[Compare the same order two ways](../../returns.html). Switch from mail to in-store return. The second hat changes eligibility because only the mail window shortened. Neither policy covers the belt.

The standalone page uses `FindQuotes` and two bounded maps. The selected words come from fictional policies. Go rules determine eligibility. The page contains both scenarios and sends no order data.

Run either example with Go 1.26.10 or later. No API key is required.

```sh
go run github.com/hupe1980/agentmesh/examples/compare_policies@v0.3.0 > comparison.html
go run github.com/hupe1980/agentmesh/examples/field_review@v0.3.0
```

## Extract several fields in one call

Pass the authorized texts in the order you want reviewers to see them. The model receives local numbers, descriptions and passage bodies. Field keys, source IDs, scores and metadata stay in the application.

```go
docs := []retrieval.Document{
    {ID: "R2", PageContent: "By mail within 14 days. In store within 30 days."},
}
fields := []agent.Field{
    {Key: "mail", Description: "Postal return window"},
    {Key: "store", Description: "In-store return window"},
    {Key: "fee", Description: "Restocking fee"},
}
rows, err := agent.ExtractFields(ctx, mdl, docs, fields)
if err != nil {
    return err
}
for _, row := range rows {
    if len(row.Matches) == 0 {
        fmt.Println(row.Key, "needs review")
    }
    for _, q := range row.Matches {
        fmt.Printf("%s · %s [%d,%d) %q\n",
            row.Key, q.Source.ID, q.Start, q.End, q.Text)
    }
}
```

A missing fee stays unresolved. Two offers can supply different lead times. Both remain visible. Even an exact quote can refer to the wrong field, so check the surrounding clause before applying a rule.

## What does a match prove?

The excerpt occurs exactly once in the specified passage. `Source.Number` is the one-based input position even when IDs repeat. `Start` and `End` are UTF-8 byte offsets into `PageContent`. Recheck access and the original revision before rendering escaped text. For a chunked document, [translate the offsets](@/docs/vectorstore.md#index-an-immutable-revision).

| Input | Limit |
| --- | --- |
| Fields | 1–8 distinct keys matching `[a-z][a-z0-9_]{0,31}`, each with a nonblank description up to 256 bytes |
| Passages | 0–8 nonblank UTF-8 texts. The encoded fields and passages together must fit 16 KiB |
| Reply | 16 KiB and at most 16 picks across all fields |

An empty passage list skips generation. Otherwise the helper requests one selection. Invalid input returns `agent.ErrInvalidFields`. A malformed, duplicate or ambiguous pick rejects the whole response with `agent.ErrInvalidQuote`. Ask for a longer clause when a short phrase occurs twice.
