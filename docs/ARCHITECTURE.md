# Architecture

`xs-bagua` is two thin layers over one contract:
1. `xsclient` — exact mapping of the cross.stream store HTTP API (Unix socket,
   TCP, NDJSON/SSE). No hidden retries and no destructive calls by default.
2. `bagua` — the 8-trigram epistemic envelope and guard validator from the
   Bagua Protocol v2.1. The oracle byte matches nixconfig `flake/bagua.nix`.

`sxsbagua serve` exposes both over an MCP Streamable-HTTP endpoint in the same
image as `fleet-mcp` and `kiro-mcp` (Bearer / X-Xs-Token / ?token=).
