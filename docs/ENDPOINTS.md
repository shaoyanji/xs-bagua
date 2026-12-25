# xs endpoints — full reference and mapping to xs-bagua

| xs surface | HTTP | xs-bagua CLI | MCP tool |
| --- | --- | --- | --- |
| cat / follow | `GET /` (+ `topic,from,after,new,limit,last,follow,with-timestamp`) | `xsbagua cat` | `xs_cat` |
| append | `POST /append/{topic}?ttl=` + `xs-meta` | `xsbagua append` | `xs_append` |
| append batch | `POST /append-batch` NDJSON <=1024 | `-` (library: `xsclient.AppendBatch`) | `-` |
| get frame | `GET /{id}` | `xsbagua get` | `xs_get` |
| last | `GET /last[/{topic}]?last=N` | `xsbagua last` | `xs_last` |
| CAS post/get | `POST /cas`, `GET /cas/{hash}` | `xsbagua cas-post/cas` | `xs_cas_post/xs_cas_get` |
| delete | `DELETE /{id}` | `xsbagua delete ADDR ID --allow-delete` (refused otherwise) | not exposed |
| version | `GET /version` | library only (`xsclient.Version`) | not exposed |
| gc / import / eval | `POST /gc`, `POST /import`, `POST /eval` | not exposed | not exposed |

Frame JSON shape: `{id,topic,hash,meta,ttl}` (content fetched via `GET /cas/{hash}`
or returned by cat). Frames are ordered by SCRU128 id. Topic wildcards: `a.*`,
`*`, comma lists.

Bagua envelope in `xs-meta`: `{"bagua":{...}}`; canonical tag
`[bagua:<trigram>:<bits>:<code>:<meaning>:<act>]`.
Runtime topics `xs.*` are read-only to this client (append refused to `xs.*`).

## MCP server

`xsbagua serve` answers `POST /` (JSON-RPC 2.0: `initialize`, `ping`, `tools/list`,
`tools/call`), `GET /` (info JSON) and `GET /healthz`. `POST /` and `GET /`
need the token when one is set, as `Authorization: Bearer`, `X-Xs-Token` or
`?token=`; `/healthz` is always open. Tools: `xs_append` (guard on by default,
`guard=false` skips it), `xs_cat` (bounded, default limit 100, max 1000, no
follow), `xs_last`, `xs_get`, `xs_cas_post`, `xs_cas_get` (text, max 1 MiB),
`bagua_classify` (no store access), `bagua_validate`. Tool failures, including
guard violations, return `isError: true`.
