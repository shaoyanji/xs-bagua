# Architecture

`xs-bagua` is two thin layers over one contract:
1. `xsclient` — exact mapping of the cross.stream store HTTP API (Unix socket,
   TCP, NDJSON/SSE). No hidden retries and no destructive calls by default.
2. `bagua` — the 8-trigram epistemic envelope and guard validator from the
   Bagua Protocol v2.1. The oracle byte matches nixconfig `flake/bagua.nix`.

`xsbagua serve` exposes both over an MCP Streamable-HTTP endpoint in the same
image as `fleet-mcp` and `kiro-mcp` (Bearer / X-Xs-Token / ?token=).

## Packages

| Package | Role |
| --- | --- |
| `bagua` | Trigram table, `Envelope`, oracle byte, tag, `Extract` (kun advisory for frames without `meta.bagua`), guard rules (`Check`, `Replay`, `Fanin`). Pure, no I/O. |
| `xsclient` | Store HTTP client: address parsing (Unix socket, `unix://`, `http://`, `host:port`, `$XS_ADDR`), topic/TTL/id validation, cat (NDJSON and SSE), append, append-batch, get, last, CAS, version, guarded delete. |
| `app` | Logic shared by CLI and MCP: `Append` (build envelope, optional guard, write), `Annotate`, `Validate`. |
| `mcpsrv` | JSON-RPC 2.0 handler: `POST /`, `GET /` info, `GET /healthz`, token auth. |
| `internal/fakexs` | In-memory fake store used by the tests. |

## Envelope and guards

`Append` writes `meta.bagua` (the JSON envelope) and `meta.tag` (the tag line);
user meta may not use those two keys. The envelope also carries the guard
inputs (`blocker`, `gap`, `stop_reason`, `target_ref`, `provenance`, `dry_run`,
`stale`) when set. The oracle byte is recomputed and checked when reading; a
frame whose envelope is missing or inconsistent is returned with the `kun`
envelope and an advisory, never dropped.

Guard state is derived by replaying the topic window oldest to newest:

- `kan` and `xun` become active when seen. `li` with provenance or `gen` clears both.
- `qian` needs an earlier `li` or `dui` and no active `kan` or `xun`.
- `zhen` is blocked by active `kan` unless it is a dry-run, and needs an earlier `li` or a dry-run.
- `--stale` turns the posture into `kan` (default gap `stale ref/HEAD`) and blocks `qian` and `zhen` until a `dui`.
- Required fields: `xun` blocker, `kan` gap, `gen` stop reason, `dui` target ref, `li` provenance.

These clearing rules for `xun` and the stale handling are this implementation's
reading of SPEC.md, which does not define them exactly.

Evidence tiers map to ranks: eval 0, test 1, source 2, doc 3, heuristic 4,
hearsay 5, prose 6, none 7 (default). SPEC.md fixes only `eval` = 0.
