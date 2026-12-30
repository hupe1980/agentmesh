# Choose tools for one task

```sh
go run ./examples/tool_bundles
go test -race -v -run '^TestBundle' ./examples/tool_bundles
```

This application example groups 100 synthetic read-only tools by task. It matches English words to host tags. A task may need more than one tool.

| Request or event | Result |
| --- | --- |
| `Track my order` | Offer order lookup and tracking together |
| `Help with my order` | Choose tracking or returns. The scripted user picks tracking |
| `Private credit` | Ask for a rephrase. The unavailable credit task stays hidden |
| Permission revoked before the call | No business read for that operation |
| Winner exceeds five tools or 8,192 JSON bytes | Refuse the whole task |

Supply a fresh immutable catalog for each permission version and keep pending choices inside one serialized session. A choice expires in one minute. Check the user and object again in the tool. A tool choice cannot authorize a write.

The replay compares all permitted definitions, the first five and the selected bundle on the same 40 requests. It counts complete tool sets and JSON bytes. Token usage and model quality depend on the provider.
