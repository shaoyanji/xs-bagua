# xs-bagua — build spec (v3, reviewed 3x)

Status: reviewed v1 (scope), v2 (endpoints/guards/acceptance tightened), v3
(acceptance vs non-goals verified against the repo-readiness contract).
Build target: autonomous Kiro cloud session on `shaoyanji/xs-bagua`.

## Goal
A dependency-free Go client, CLI and MCP server that (1) implements the xs
cross.stream store HTTP API precisely, and (2) wraps every frame with a Bagua
epistemic envelope that is validated against the protocol guards and is
greppable by bagua-grep.

## Transport
Address may be a Unix socket path (e.g. `./store/sock`), `unix:///path`,
`http://host:port`, `host:port`, or `$XS_ADDR`. Use `net.Dial("unix", ...)`
with a custom http.Transport for sockets.

## xs operations (must match cablehead/xs store API)
- Cat: `GET /?follow=&new=&after=&from=&limit=&last=&topic=&with-timestamp=`
  (NDJSON; `Accept: text/event-stream` for SSE follow).
- Append: `POST /append/{topic}?ttl=...` with base64 `xs-meta` header.
- AppendBatch: `POST /append-batch` NDJSON, <=1024 frames.
- Get: `GET /{id}`; Last: `GET /last[/{topic}]?last=N`.
- CAS: `POST /cas` (raw body -> hash text), `GET /cas/{hash}`.
- Version: `GET /version`.
Reject invalid topics (`[A-Za-z_][A-Za-z0-9_.-]*`, <=255, no `..`, no trailing dot).
Never call `DELETE /{id}` unless `--allow-delete` is explicitly passed to the CLI
(append-only by default).

## Bagua envelope
Every append accepts flags `--trigram NAME --holds --evidence-tier TIER
--pareto-parity=bool --no-ontology --no-policy` and builds the canonical
`bagua` object (see shared conventions) stored in `xs-meta` under `bagua`, plus
a human tag line in `meta.tag`. Server/CLI validates `OracleByte` and echo it.
For reads, extract `meta.bagua`; frames without it are reported with `kun`
(ungrounded) advisory, never dropped.

## Guard validation before append
`xsbagua validate` and `xsbagua append --guard` reject:
- qian while the most recent posture in the topic window has active kan or xun,
- zhen while kan is active without dry-run/li,
- xun without `--blocker`, kan without `--gap`, gen without `--stop-reason`,
  dui without `--target-ref`, li without `--provenance`.
Exit 2 on guard violation with a message naming the rule.

## CLI
    xsbagua append ADDR TOPIC [--meta JSON] [--ttl T] --trigram NAME [bagua flags]
    xsbagua cat ADDR [--topic GLOB] [--last N] [--limit N] [--follow] [--json]
    xsbagua last ADDR [TOPIC]
    xsbagua get ADDR ID
    xsbagua cas-post ADDR FILE ; xsbagua cas ADDR HASH
    xsbagua validate ADDR TOPIC [--limit 50]
    xsbagua serve [--addr 127.0.0.1:8110] [--xs ADDR] [--token-env XS_BAGUA_TOKEN]
                  [--token TOKEN]
    xsbagua explain

## MCP server (`serve`)
Same shape as fleet-mcp/kiro-mcp: stateless JSON-RPC 2.0 at `POST /`,
`GET /healthz`, auth via `Authorization: Bearer`, `X-Xs-Token`, `?token=`
(optional when token unset), `GET /` info JSON. Tools:
`xs_append`, `xs_cat`, `xs_last`, `xs_get`, `xs_cas_post`, `xs_cas_get`,
`bagua_classify`, `bagua_validate`. All mutating writes are explicit (no
hidden writes); append tool returns the frame id + bagua tag.

## Tests
httptest fake xs server over TCP (and a unix-socket test when supported):
append meta round-trip, topic validation, cat query params, last, get, cas,
guard accept/reject for every trigram, MCP initialize/tools/list/tools/call,
auth 401/200 for all three token forms.


## Shared conventions (must be honored)

### Bagua epistemic annotation (bagua-greppable)
Every record, report, frame metadata and doc section MUST be taggable with the
canonical Bagua tag:

    [bagua:<trigram>:<bits>:<code>:<meaning>:<act>]

Examples: `[bagua:li:101:5:evidenced-policy:ground]`,
`[bagua:kan:010:2:ontology-only:uncertainty]`.
The JSON form is an object under key `bagua`:

    {"v":1,"trigram":"li","bits":"101","code":5,"meaning":"evidenced-policy",
     "act":"ground","evidence_tier":"eval","evidence_rank":0,
     "pareto_parity":true,"holds":true,"byte":5}

Trigram table (code = bit0 epistemics + bit1 ontology + bit2 policy):
| glyph | name | bits | code | meaning | act |
| --- | --- | --- | --- | --- | --- |
| ☰ | qian | 111 | 7 | full-triad-oracle | synthesize |
| ☱ | dui | 110 | 6 | structural-policy | validate |
| ☲ | li | 101 | 5 | evidenced-policy | ground |
| ☳ | zhen | 100 | 4 | policy-boundary | act |
| ☴ | xun | 011 | 3 | typed-claim | tension |
| ☵ | kan | 010 | 2 | ontology-only | uncertainty |
| ☶ | gen | 001 | 1 | epistemic-only | halt |
| ☷ | kun | 000 | 0 | ungrounded-prose | eof |

Oracle byte (from nixconfig flake/bagua.nix):
`byte = code + evidence_rank*8 + (pareto_parity ? 64 : 0) + (holds ? 128 : 0)`.

Guard rules used by any validator:
- qian (☰ synthesize) requires prior li or dui, and NO active kan or xun.
- xun (☴ tension) requires a typed blocker and blocks qian until cleared.
- kan (☵ uncertainty) requires an explicit gap, blocks qian and zhen (act)
  until cleared by li with proof or gen (halt).
- zhen (☳ act) requires li or a recorded dry-run, and is blocked by kan.
- gen (☶ halt) requires a stop reason.
- dui (☱ validate) requires a target reference.
- li (☲ ground) requires provenance (exact output, diff, sha or file:line).
- kun (☷ eof) is out-of-band transport only and is never a semantic claim.
- Fan-in precedence (defensive beats forward): gen > xun > kan > dui > zhen > li > qian > kun.
- A stale ref/HEAD downgrades the current posture to kan and forces dui.

### xs (cross.stream) endpoint contract (cablehead/xs)
The store HTTP API is exposed on a Unix socket (`./store/sock`) or TCP/iroh:
- `GET /` — cat stream. Query: `follow` (`true` or heartbeat ms), `new`, `after`,
  `from`, `limit`, `last`, `topic`, `with-timestamp`. NDJSON by default; SSE when
  `Accept: text/event-stream`. Topic globs: `prefix.*`, `*`, comma list.
- `POST /append/{topic}` — append frame body; optional `?ttl=forever|ephemeral|time:<ms>|last:<n>`;
  header `xs-meta: base64(JSON)`. Returns frame JSON.
- `POST /append-batch` — NDJSON lines `{topic,meta?,ttl?,hash?}`, max 1024 frames,
  all-or-nothing, commit together.
- `GET /{id}` — get one frame by SCRU128 id (404 when absent).
- `DELETE /{id}` — remove a frame (204); clients should refuse this in append-only modes.
- `GET /last[/{topic}]` — newest frame(s); `last=<n>` returns NDJSON.
- `POST /cas` — store content, returns content hash; `GET /cas/{hash}` — fetch raw content.
- `POST /gc`, `POST /import`, `POST /eval` (Nushell), `GET /version`.
Topics: `[A-Za-z_][A-Za-z0-9_.-]*`, max 255 bytes, no `..`, no trailing dot.
`xs.*` is runtime-owned (`xs.actor.*`, `xs.service.*`, `xs.action.*`, `xs.module.*`,
`xs.threshold`, `xs.pulse`, `xs.lagged`). Runtime-owned topics use the 9-event
lifecycle vocabulary (`create`, `active`, `term`, `fin.*`).
A follower that lags receives `xs.lagged` with `{skipped:N}`; resume with `after=<last id>`.

### Repo readiness contract
- README.md with badges, one-paragraph purpose, quickstart, docs links, demo link.
- docs/ with at least ARCHITECTURE.md and ENDPOINTS.md (or equivalent).
- site/index.html: self-contained static demo (no external JS/CDN), works on GitHub Pages.
- .github/workflows/ci.yml: language toolchain check (go vet ./... && go test ./... for Go).
- .github/workflows/pages.yml: deploy ./site to GitHub Pages.
- MIT LICENSE, .gitignore, Makefile is optional.
- No secrets, no personal hostnames hard-coded as required defaults.
- Do NOT run heavy builds locally on the fleet hosts; CI/cloud sandbox only.

## Build rules for Kiro
Implement the project completely against this SPEC.md. Keep the Go module
dependency-free (standard library only; YAML/JSON handled with JSON, or a tiny
hand parser — no external modules; `go.mod` with `go 1.23` is fine). Write unit
tests for all pure logic. Run `go vet ./...` and `go test ./...` inside the Kiro
cloud sandbox. Commit everything to `main` and push. Keep README/site accurate;
update them if implementation details differ. Do not add claims you did not test.
Report: files changed, commands run, test output summary.

