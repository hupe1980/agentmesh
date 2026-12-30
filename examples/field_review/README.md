# Review fields against source text

```sh
go run ./examples/field_review
```

The first form shows two return windows and a missing fee. The second keeps both suppliers’ dispatch estimates. Each match includes the passage ID and the half-open UTF-8 byte range.

The example uses a scripted model. `agent.ExtractFields` checks that each excerpt occurs exactly once in its passage. Check which offer applies before using a value.

[Source](main.go) · [Field review guide](../../site/content/docs/field-review.md)
