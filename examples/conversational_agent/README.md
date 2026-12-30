# Recall earlier turns

Run from the repository root. This example uses a deterministic graph and a
bounded in-process history. It makes no network requests and needs no API key.

```sh
go run ./examples/conversational_agent
```

```text
first → I'll remember that.
first → Your name is Alice.
second → I don't know your name yet.
```

Each call sends just the new human message. The wrapper prepends earlier turns
from the selected session and stores the new message and completed answer.
Choose the session ID in the host after authorizing the caller. Serialize
turns within a session.

[Source](main.go) · [Guide](../../site/content/docs/memory.md)
