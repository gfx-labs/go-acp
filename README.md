# go-acp

Go implementation of the [Agent Client Protocol
(ACP)](https://agentclientprotocol.com): JSON-RPC 2.0 over
newline-delimited messages, with the protocol's types generated from the
pinned schema in `schema/` (1.39.1).

```sh
go get github.com/gfx-labs/go-acp
```

```go
import acp "github.com/gfx-labs/go-acp"
```

- `NewAgentSideConnection(agent, w, r, logger, opts...)`: the agent's end.
  It calls your `acp.Agent` for each client request and its methods call
  the client. A request or notification that fails its type's `Validate`
  gets `-32602` before your method runs: a required member that is missing
  or null, an empty ID such as `sessionId`, a null in a list of strings, or
  an integer out of its range, at any depth. Until `initialize` has
  succeeded, every other request of the protocol gets `-32600` and its
  notifications are dropped. `_`-prefixed extension methods are let through.
- `NewClientSideConnection(client, w, r, logger, opts...)`: the client's end. It
  calls your `acp.Client` for agent requests and `session/update`, and its
  methods (`Initialize`, `NewSession`, `LoadSession`, `Prompt`, `Cancel`,
  ...) call the agent. Agents are third-party programs, so params that fail
  `Validate` are logged at debug and still passed on.
- `Serve(ctx)` reads until the reader ends. Requests run on their own
  goroutine. Notifications and responses are handled in order, so
  `session/update` arrives in order. `Arrival(ctx)` gives a message's
  position in the read order, for ordering a `session/cancel` against
  prompts.
- `WithMaxMessageSize(n)` limits inbound messages to n bytes. A longer one
  ends `Serve` with `ErrMessageTooLarge`. The default is no limit.
- `Patch[T]` holds an update field for which null means clear, such as the
  `title` of a `session_info_update`: unset (absent), `PatchNull` or
  `PatchSet(v)`.
- `Meta` is the `_meta` of a type. `Get` and `Set` decode and encode one
  key. Values the schema leaves open, such as `rawInput` and the data of an
  error, are `jsontext.Value`, so a number keeps every digit.
- `acptest` drives an agent from a test with raw JSON lines.

Requires Go 1.27 (`encoding/json/v2`). Dependencies: `valyala/bytebufferpool`,
and `stretchr/testify` in tests.

## Generated code

The `*_gen.go` files come from `internal/acpgen`, a modified copy of the
generator in [coder/acp-go-sdk](https://github.com/coder/acp-go-sdk)
(Apache-2.0). Its README lists the changes. Regenerate after changing the
schema or the generator:

```sh
go generate ./...
```

`v2/` (package `github.com/gfx-labs/go-acp/v2`) is the same library
generated from the ACP v2 pre-release schema in `v2/schema/`
(`schema-v2.0.0-beta.9`). v2 is not final upstream, so its API can change
in any release.

To update a schema, download the assets of the upstream `schema-v1.*` or
`schema-v2.*` release into `schema/` or `v2/schema/` and regenerate:

```sh
gh release download schema-v1.39.1 -R agentclientprotocol/agent-client-protocol -D schema --clobber
```

CI fails when the committed files differ from what the generator writes.

## Origin

Extracted from `pkg/acp` in towa, with history.

## Check

```sh
go build ./... && go vet ./... && go test ./... && golangci-lint run ./...
(cd internal/acpgen && go vet ./... && go test ./...)
```

## License

Apache-2.0.
