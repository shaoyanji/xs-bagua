// Package mcpsrv serves xs and bagua tools over stateless JSON-RPC 2.0 (MCP).
package mcpsrv

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/shaoyanji/xs-bagua/app"
	"github.com/shaoyanji/xs-bagua/bagua"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

const (
	maxRequest   = 4 << 20
	maxCASText   = 1 << 20
	defaultLimit = 100
	maxCatLimit  = 1000
	opTimeout    = 30 * time.Second
	defaultProto = "2025-03-26"
	serverName   = "xs-bagua"
)

// Server is the MCP HTTP handler. Token may be empty (no auth).
type Server struct {
	Client  *xsclient.Client
	Token   string
	Version string
}

// Handler returns the HTTP handler: POST / (JSON-RPC), GET / (info),
// GET /healthz.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		fmt.Fprintln(w, "ok")
	})
	mux.HandleFunc("/", s.root)
	return mux
}

func (s *Server) authorized(r *http.Request) bool {
	if s.Token == "" {
		return true
	}
	cands := []string{r.Header.Get("X-Xs-Token"), r.URL.Query().Get("token")}
	if a := r.Header.Get("Authorization"); len(a) > 7 && strings.EqualFold(a[:7], "bearer ") {
		cands = append(cands, strings.TrimSpace(a[7:]))
	}
	for _, c := range cands {
		if c != "" && subtle.ConstantTimeCompare([]byte(c), []byte(s.Token)) == 1 {
			return true
		}
	}
	return false
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func (s *Server) root(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	if !s.authorized(r) {
		w.Header().Set("WWW-Authenticate", `Bearer realm="xs-bagua"`)
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "unauthorized"})
		return
	}
	switch r.Method {
	case http.MethodGet:
		names := make([]string, len(tools))
		for i, t := range tools {
			names[i] = t.Name
		}
		writeJSON(w, 200, map[string]any{"name": serverName, "version": s.Version, "protocol": "MCP JSON-RPC 2.0 over POST /", "tools": names})
	case http.MethodPost:
		s.rpc(w, r)
	default:
		w.Header().Set("Allow", "GET, POST")
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
	}
}

type rpcReq struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type rpcErr struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type rpcResp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *rpcErr         `json:"error,omitempty"`
}

func (s *Server) rpc(w http.ResponseWriter, r *http.Request) {
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequest+1))
	if err != nil || len(body) > maxRequest {
		writeJSON(w, http.StatusRequestEntityTooLarge, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32600, "request too large"}})
		return
	}
	var req rpcReq
	if err := json.Unmarshal(body, &req); err != nil {
		writeJSON(w, 200, rpcResp{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &rpcErr{-32700, "parse error"}})
		return
	}
	isNotification := len(req.ID) == 0
	reply := func(result any, e *rpcErr) {
		id := req.ID
		if len(id) == 0 {
			id = json.RawMessage("null")
		}
		writeJSON(w, 200, rpcResp{JSONRPC: "2.0", ID: id, Result: result, Error: e})
	}
	if req.JSONRPC != "2.0" || req.Method == "" {
		reply(nil, &rpcErr{-32600, "invalid request"})
		return
	}
	if isNotification {
		w.WriteHeader(http.StatusAccepted)
		return
	}
	switch req.Method {
	case "initialize":
		var p struct {
			ProtocolVersion string `json:"protocolVersion"`
		}
		_ = json.Unmarshal(req.Params, &p)
		if p.ProtocolVersion == "" {
			p.ProtocolVersion = defaultProto
		}
		reply(map[string]any{
			"protocolVersion": p.ProtocolVersion,
			"capabilities":    map[string]any{"tools": map[string]any{}},
			"serverInfo":      map[string]any{"name": serverName, "version": s.Version},
		}, nil)
	case "ping":
		reply(map[string]any{}, nil)
	case "tools/list":
		reply(map[string]any{"tools": tools}, nil)
	case "tools/call":
		var p struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if err := json.Unmarshal(req.Params, &p); err != nil || p.Name == "" {
			reply(nil, &rpcErr{-32602, "invalid params: name required"})
			return
		}
		if !knownTool(p.Name) {
			reply(nil, &rpcErr{-32602, "unknown tool " + p.Name})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), opTimeout)
		defer cancel()
		out, err := s.call(ctx, p.Name, p.Arguments)
		if err != nil {
			reply(toolResult(err.Error(), true), nil)
			return
		}
		b, _ := json.MarshalIndent(out, "", "  ")
		reply(toolResult(string(b), false), nil)
	default:
		reply(nil, &rpcErr{-32601, "method not found: " + req.Method})
	}
}

func toolResult(text string, isErr bool) map[string]any {
	return map[string]any{"content": []map[string]string{{"type": "text", "text": text}}, "isError": isErr}
}

// Tool is an MCP tool descriptor.
type Tool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
}

func schema(required []string, props map[string]any) map[string]any {
	s := map[string]any{"type": "object", "properties": props}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

func str(desc string) map[string]any  { return map[string]any{"type": "string", "description": desc} }
func num(desc string) map[string]any  { return map[string]any{"type": "integer", "description": desc} }
func flag(desc string) map[string]any { return map[string]any{"type": "boolean", "description": desc} }

func baguaProps(p map[string]any) map[string]any {
	p["trigram"] = str("trigram name or glyph: qian dui li zhen xun kan gen kun")
	p["holds"] = flag("oracle byte +128")
	p["evidence_tier"] = str("eval|test|source|doc|heuristic|hearsay|prose|none (default none)")
	p["pareto_parity"] = flag("oracle byte +64")
	p["no_ontology"] = flag("assert the trigram has no ontology bit")
	p["no_policy"] = flag("assert the trigram has no policy bit")
	p["blocker"] = str("typed blocker (required by xun)")
	p["gap"] = str("explicit gap (required by kan)")
	p["stop_reason"] = str("stop reason (required by gen)")
	p["target_ref"] = str("target reference (required by dui)")
	p["provenance"] = str("exact output, diff, sha or file:line (required by li)")
	p["dry_run"] = flag("record this frame as a dry-run")
	p["stale"] = flag("stale ref/HEAD: downgrade to kan and force dui")
	return p
}

var tools = []Tool{
	{"xs_append", "Append a frame wrapped in a bagua envelope (explicit write). Guard checks run by default (set guard=false to skip). Returns frame id, tag and oracle byte.",
		schema([]string{"topic", "trigram"}, baguaProps(map[string]any{
			"topic":   str("xs topic"),
			"content": str("frame body (text)"),
			"meta":    map[string]any{"type": "object", "description": "extra meta (keys bagua and tag are reserved)"},
			"ttl":     str("forever|ephemeral|time:<ms>|last:<n>"),
			"guard":   flag("run guard validation against the recent topic window (default true)"),
			"window":  num("frames consulted by the guard (default 50)"),
		}))},
	{"xs_cat", "Read frames (bounded, no follow). Frames without meta.bagua are returned with a kun advisory.",
		schema(nil, map[string]any{"topic": str("topic glob"), "last": num("newest N"), "limit": num("max frames (default 100, max 1000)"), "after": str("id exclusive"), "from": str("id inclusive")})},
	{"xs_last", "Newest frame(s) of a topic (or all topics).",
		schema(nil, map[string]any{"topic": str("topic"), "last": num("count (default 1)")})},
	{"xs_get", "Get one frame by id.", schema([]string{"id"}, map[string]any{"id": str("frame id")})},
	{"xs_cas_post", "Store text in the content-addressable store (explicit write); returns the hash.",
		schema([]string{"content"}, map[string]any{"content": str("text to store")})},
	{"xs_cas_get", "Fetch content by hash (text, max 1 MiB).", schema([]string{"hash"}, map[string]any{"hash": str("content hash")})},
	{"bagua_classify", "Build the bagua envelope, tag and oracle byte for a posture. No store access.",
		schema([]string{"trigram"}, baguaProps(map[string]any{}))},
	{"bagua_validate", "Replay the guards over the last N frames of a topic; reports rule violations.",
		schema([]string{"topic"}, map[string]any{"topic": str("xs topic"), "limit": num("window size (default 50)")})},
}

func knownTool(n string) bool {
	for _, t := range tools {
		if t.Name == n {
			return true
		}
	}
	return false
}

func decodeArgs(raw json.RawMessage, v any) error {
	if len(raw) == 0 || string(raw) == "null" {
		raw = json.RawMessage("{}")
	}
	if err := json.Unmarshal(raw, v); err != nil {
		return fmt.Errorf("invalid arguments: %w", err)
	}
	return nil
}

func (s *Server) call(ctx context.Context, name string, raw json.RawMessage) (any, error) {
	c := s.Client
	needStore := name != "bagua_classify"
	if needStore && c == nil {
		return nil, fmt.Errorf("no xs store configured")
	}
	switch name {
	case "xs_append":
		var a struct {
			bagua.Spec
			Topic   string         `json:"topic"`
			Content string         `json:"content"`
			Meta    map[string]any `json:"meta"`
			TTL     string         `json:"ttl"`
			Guard   *bool          `json:"guard"`
			Window  int            `json:"window"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		guard := a.Guard == nil || *a.Guard
		res, err := app.Append(ctx, c, app.AppendRequest{Topic: a.Topic, Body: []byte(a.Content), Meta: a.Meta, TTL: a.TTL, Bagua: a.Spec, Guard: guard, Window: a.Window})
		if err != nil {
			return nil, err
		}
		return map[string]any{"id": res.Frame.ID, "topic": res.Frame.Topic, "tag": res.Tag, "byte": res.Bagua.Byte, "bagua": res.Bagua, "guarded": guard}, nil
	case "xs_cat":
		var a struct {
			Topic string `json:"topic"`
			Last  int    `json:"last"`
			Limit int    `json:"limit"`
			After string `json:"after"`
			From  string `json:"from"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		if a.Limit <= 0 {
			a.Limit = defaultLimit
		}
		if a.Limit > maxCatLimit {
			a.Limit = maxCatLimit
		}
		fs, err := c.CatAll(ctx, xsclient.CatOptions{Topic: a.Topic, Last: a.Last, Limit: a.Limit, After: a.After, From: a.From})
		if err != nil {
			return nil, err
		}
		return app.AnnotateAll(fs), nil
	case "xs_last":
		var a struct {
			Topic string `json:"topic"`
			Last  int    `json:"last"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		if a.Last <= 0 {
			a.Last = 1
		}
		fs, err := c.Last(ctx, a.Topic, a.Last)
		if err != nil {
			return nil, err
		}
		return app.AnnotateAll(fs), nil
	case "xs_get":
		var a struct {
			ID string `json:"id"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		f, err := c.Get(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		return app.Annotate(f), nil
	case "xs_cas_post":
		var a struct {
			Content string `json:"content"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		h, err := c.CASPost(ctx, []byte(a.Content))
		if err != nil {
			return nil, err
		}
		return map[string]string{"hash": h}, nil
	case "xs_cas_get":
		var a struct {
			Hash string `json:"hash"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		b, err := c.CASGet(ctx, a.Hash)
		if err != nil {
			return nil, err
		}
		if len(b) > maxCASText {
			return nil, fmt.Errorf("content is %d bytes, over the %d byte tool limit", len(b), maxCASText)
		}
		return map[string]string{"hash": a.Hash, "content": string(b)}, nil
	case "bagua_classify":
		var a bagua.Spec
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		env, err := bagua.Build(a)
		if err != nil {
			return nil, err
		}
		return map[string]any{"tag": env.Tag(), "byte": env.Byte, "bagua": env, "violations_on_empty_window": bagua.Check(bagua.State{}, env)}, nil
	case "bagua_validate":
		var a struct {
			Topic string `json:"topic"`
			Limit int    `json:"limit"`
		}
		if err := decodeArgs(raw, &a); err != nil {
			return nil, err
		}
		return app.Validate(ctx, c, a.Topic, a.Limit)
	}
	return nil, fmt.Errorf("unknown tool %s", name)
}
