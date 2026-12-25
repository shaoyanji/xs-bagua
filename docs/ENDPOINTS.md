# xs endpoints — full reference and mapping to xs-bagua

| xs surface | HTTP | xs-bagua CLI | MCP tool |
| --- | --- | --- | --- |
| cat / follow | `GET /` (+ `topic,from,after,new,limit,last,follow,with-timestamp`) | `xsbagua cat` | `xs_cat` |
| append | `POST /append/{topic}?ttl=` + `xs-meta` | `xsbagua append` | `xs_append` |
| append batch | `POST /append-batch` NDJSON <=1024 | `-` | `-` |
| get frame | `GET /{id}` | `xsbagua get` | `xs_get` |
| last | `GET /last[/{topic}]?last=N` | `xsbagua last` | `xs_last` |
| CAS post/get | `POST /cas`, `GET /cas/{hash}` | `xsbagua cas-post/cas` | `xs_cas_post/xs_cas_get` |
| delete | `DELETE /{id}` | refused unless `--allow-delete` | not exposed |
| gc / import / eval / version | `POST /gc`, `POST /import`, `POST /eval`, `GET /version` | not exposed | not exposed |

Frame JSON shape: `{id,topic,hash,meta,ttl}` (content fetched via `GET /cas/{hash}`
or returned by cat). Frames are ordered by SCRU128 id. Topic wildcards: `a.*`,
`*`, comma lists.

Bagua envelope in `xs-meta`: `{"bagua":{...}}`; canonical tag
`[bagua:<trigram>:<bits>:<code>:<meaning>:<act>]`.
Runtime topics `xs.*` are read-only to this client (append refused to `xs.*`).
