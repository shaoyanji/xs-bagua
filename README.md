# xs-bagua

![banner](assets/banner.png)


**Unify the xs event stream with Bagua epistemics.**

[![Go](https://img.shields.io/badge/Go-1.23+-00ADD8?logo=go)](https://go.dev/)
[![CI](https://github.com/shaoyanji/xs-bagua/actions/workflows/ci.yml/badge.svg)](https://github.com/shaoyanji/xs-bagua/actions/workflows/ci.yml)
[![Pages](https://github.com/shaoyanji/xs-bagua/actions/workflows/pages.yml/badge.svg)](https://github.com/shaoyanji/xs-bagua/actions/workflows/pages.yml)
[![demo](https://img.shields.io/badge/demo-GitHub%20Pages-58a6ff)](https://shaoyanji.github.io/xs-bagua/)
[![spec](https://img.shields.io/badge/spec-SPEC.md-blue)](SPEC.md)

xs cross.stream endpoint client + Bagua epistemic envelope + MCP server

## Quick start

```bash
go build -o xsbagua .          # standard library only, Go 1.23+
go vet ./... && go test ./... -count=1

# append a grounded frame, guard-checked against the last 50 frames of the topic
./xsbagua append ./store/sock agent.turns --trigram li --provenance out.txt:1 \
    --evidence-tier eval --holds --guard --body "tests passed"
./xsbagua cat ./store/sock --topic 'agent.*' --last 20      # prints id, topic, bagua tag
./xsbagua validate ./store/sock agent.turns                 # exit 2 on guard violation
./xsbagua explain                                           # trigrams, oracle byte, guards

# MCP server (stateless JSON-RPC at POST /, GET /healthz)
XS_BAGUA_TOKEN=... ./xsbagua serve --addr 127.0.0.1:8110 --xs ./store/sock
```

ADDR is a Unix socket path, `unix:///path`, `http://host:port`, `host:port`, or
`-` / empty to use `$XS_ADDR`. Exit codes: 0 ok, 1 error, 2 guard violation.
The client never sends `DELETE /{id}` unless `xsbagua delete ... --allow-delete`
is used, and refuses appends to runtime-owned `xs.*` topics.

Packages: `bagua` (trigrams, envelope, guards), `xsclient` (store HTTP API),
`app` (shared append/validate logic), `mcpsrv` (MCP server). Tests run against
an in-memory fake xs server (`internal/fakexs`) over TCP and a Unix socket; they
have not been run against a real cross.stream store.

See [`docs/`](docs/) for endpoints and architecture, [`SPEC.md`](SPEC.md) for the
reviewed build spec, and the [live demo](https://shaoyanji.github.io/xs-bagua/).

## Bagua epistemics

Every record/report this project emits can carry the canonical tag
`[bagua:<trigram>:<bits>:<code>:<meaning>:<act>]` and JSON `bagua` object.
The oracle byte follows nixconfig `flake/bagua.nix`:
`byte = code + evidence_rank*8 + pareto_parity*64 + holds*128`.
See [`docs/TAGS.md`](docs/TAGS.md) or `bagua-grep legend` in the fleet.

| Glyph | Name | Bits | Meaning | Act |
| --- | --- | --- | --- | --- |
| ☰ | qian | 111 | full-triad-oracle | synthesize |
| ☱ | dui | 110 | structural-policy | validate |
| ☲ | li | 101 | evidenced-policy | ground |
| ☳ | zhen | 100 | policy-boundary | act |
| ☴ | xun | 011 | typed-claim | tension |
| ☵ | kan | 010 | ontology-only | uncertainty |
| ☶ | gen | 001 | epistemic-only | halt |
| ☷ | kun | 000 | ungrounded-prose | eof |

## License

MIT
