package mcpsrv_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shaoyanji/xs-bagua/internal/fakexs"
	"github.com/shaoyanji/xs-bagua/mcpsrv"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

func setup(t *testing.T, token string) (*httptest.Server, *fakexs.Server) {
	t.Helper()
	fx := fakexs.New()
	xs := httptest.NewServer(fx.Handler())
	t.Cleanup(xs.Close)
	c, _ := xsclient.New(xs.URL)
	m := httptest.NewServer((&mcpsrv.Server{Client: c, Token: token, Version: "test"}).Handler())
	t.Cleanup(m.Close)
	return m, fx
}

type resp struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  json.RawMessage `json:"result"`
	Error   *struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
	} `json:"error"`
}

func post(t *testing.T, url, body string, hdr map[string]string) (int, []byte) {
	t.Helper()
	req, _ := http.NewRequest("POST", url, strings.NewReader(body))
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	r, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	b, _ := io.ReadAll(r.Body)
	return r.StatusCode, b
}

func rpc(t *testing.T, url, method, params string) resp {
	t.Helper()
	body := `{"jsonrpc":"2.0","id":1,"method":"` + method + `","params":` + params + `}`
	code, b := post(t, url, body, nil)
	if code != 200 {
		t.Fatalf("%s: HTTP %d %s", method, code, b)
	}
	var r resp
	if err := json.Unmarshal(b, &r); err != nil {
		t.Fatalf("%s: %v: %s", method, err, b)
	}
	return r
}

type toolRes struct {
	Content []struct{ Type, Text string } `json:"content"`
	IsError bool                          `json:"isError"`
}

func call(t *testing.T, url, name, args string) (toolRes, map[string]any) {
	t.Helper()
	r := rpc(t, url, "tools/call", `{"name":"`+name+`","arguments":`+args+`}`)
	if r.Error != nil {
		t.Fatalf("%s: rpc error %+v", name, r.Error)
	}
	var tr toolRes
	if err := json.Unmarshal(r.Result, &tr); err != nil || len(tr.Content) != 1 {
		t.Fatalf("%s: %v %s", name, err, r.Result)
	}
	var out map[string]any
	_ = json.Unmarshal([]byte(tr.Content[0].Text), &out)
	return tr, out
}

func TestInitializeAndList(t *testing.T) {
	m, _ := setup(t, "")
	r := rpc(t, m.URL, "initialize", `{"protocolVersion":"2024-11-05"}`)
	var init struct {
		ProtocolVersion string
		ServerInfo      struct{ Name string }
		Capabilities    map[string]any
	}
	json.Unmarshal(r.Result, &init)
	if init.ProtocolVersion != "2024-11-05" || init.ServerInfo.Name != "xs-bagua" || init.Capabilities["tools"] == nil {
		t.Errorf("%s", r.Result)
	}
	if string(r.ID) != "1" || r.JSONRPC != "2.0" {
		t.Errorf("envelope %+v", r)
	}
	r = rpc(t, m.URL, "tools/list", `{}`)
	var l struct {
		Tools []struct {
			Name        string
			InputSchema map[string]any
		}
	}
	json.Unmarshal(r.Result, &l)
	got := map[string]bool{}
	for _, tl := range l.Tools {
		got[tl.Name] = true
		if tl.InputSchema["type"] != "object" {
			t.Errorf("%s schema", tl.Name)
		}
	}
	for _, n := range []string{"xs_append", "xs_cat", "xs_last", "xs_get", "xs_cas_post", "xs_cas_get", "bagua_classify", "bagua_validate"} {
		if !got[n] {
			t.Errorf("missing tool %s", n)
		}
	}
	if len(l.Tools) != 8 {
		t.Errorf("%d tools", len(l.Tools))
	}
	if r := rpc(t, m.URL, "ping", `{}`); r.Error != nil {
		t.Error("ping")
	}
}

func TestRPCErrors(t *testing.T) {
	m, _ := setup(t, "")
	var r resp
	_, b := post(t, m.URL, `{bad`, nil)
	json.Unmarshal(b, &r)
	if r.Error == nil || r.Error.Code != -32700 {
		t.Errorf("parse: %s", b)
	}
	if r := rpc(t, m.URL, "nope", `{}`); r.Error == nil || r.Error.Code != -32601 {
		t.Errorf("method: %+v", r)
	}
	if r := rpc(t, m.URL, "tools/call", `{"name":"nope"}`); r.Error == nil || r.Error.Code != -32602 {
		t.Errorf("tool: %+v", r)
	}
	if r := rpc(t, m.URL, "tools/call", `{}`); r.Error == nil || r.Error.Code != -32602 {
		t.Errorf("params: %+v", r)
	}
	code, b := post(t, m.URL, `{"jsonrpc":"2.0","method":"notifications/initialized"}`, nil)
	if code != 202 || len(b) != 0 {
		t.Errorf("notification: %d %q", code, b)
	}
	_, b = post(t, m.URL, `{"jsonrpc":"1.0","id":1,"method":"ping"}`, nil)
	json.Unmarshal(b, &r)
	if r.Error == nil || r.Error.Code != -32600 {
		t.Errorf("version: %s", b)
	}
}

func TestToolsEndToEnd(t *testing.T) {
	m, fx := setup(t, "")
	// classify: no store writes
	tr, out := call(t, m.URL, "bagua_classify", `{"trigram":"li","evidence_tier":"eval","holds":true,"pareto_parity":true}`)
	if tr.IsError || out["tag"] != "[bagua:li:101:5:evidenced-policy:ground]" || out["byte"] != float64(197) {
		t.Errorf("%+v %v", tr, out)
	}
	if tr, _ := call(t, m.URL, "bagua_classify", `{"trigram":"x"}`); !tr.IsError {
		t.Error("bad trigram should be a tool error")
	}
	if fx.FrameCount() != 0 {
		t.Fatal("classify wrote")
	}

	// append returns id + tag
	tr, out = call(t, m.URL, "xs_append", `{"topic":"mcp","content":"hi","trigram":"li","provenance":"out:1","meta":{"k":"v"}}`)
	if tr.IsError || out["id"] == "" || out["tag"] != "[bagua:li:101:5:evidenced-policy:ground]" || out["guarded"] != true {
		t.Fatalf("%+v %v", tr, out)
	}
	id := out["id"].(string)

	// guard violation is a tool error, nothing written
	tr, _ = call(t, m.URL, "xs_append", `{"topic":"mcp","trigram":"xun"}`)
	if !tr.IsError || !strings.Contains(tr.Content[0].Text, "xun-requires-blocker") {
		t.Errorf("%+v", tr)
	}
	if fx.FrameCount() != 1 {
		t.Error("guard-rejected append wrote")
	}
	// guard=false bypasses
	if tr, _ = call(t, m.URL, "xs_append", `{"topic":"mcp","trigram":"xun","blocker":"b","guard":false}`); tr.IsError {
		t.Errorf("%+v", tr)
	}
	if tr, _ = call(t, m.URL, "xs_append", `{"topic":"bad..x","trigram":"kun"}`); !tr.IsError {
		t.Error("bad topic")
	}

	// get
	_, out = call(t, m.URL, "xs_get", `{"id":"`+id+`"}`)
	if out["tag"] != "[bagua:li:101:5:evidenced-policy:ground]" || out["id"] != id {
		t.Errorf("%v", out)
	}
	if tr, _ = call(t, m.URL, "xs_get", `{"id":"0000000000000000000009999"}`); !tr.IsError {
		t.Error("missing frame")
	}

	// cat query params + limit cap + kun advisory
	call(t, m.URL, "xs_cas_post", `{"content":"x"}`) // unrelated write is explicit
	tr, _ = call(t, m.URL, "xs_cat", `{"topic":"mcp","last":5,"limit":5000,"after":"0"}`)
	q := fx.LastReq().Query
	for _, p := range []string{"topic=mcp", "last=5", "limit=1000", "after=0"} {
		if !strings.Contains(q, p) {
			t.Errorf("cat query %q lacks %s", q, p)
		}
	}
	var frames []map[string]any
	if err := json.Unmarshal([]byte(tr.Content[0].Text), &frames); err != nil || len(frames) != 2 {
		t.Fatalf("%v %s", err, tr.Content[0].Text)
	}

	// last
	tr, _ = call(t, m.URL, "xs_last", `{"topic":"mcp"}`)
	if fx.LastReq().Query != "last=1" || fx.LastReq().Path != "/last/mcp" {
		t.Errorf("%+v", fx.LastReq())
	}
	json.Unmarshal([]byte(tr.Content[0].Text), &frames)
	if len(frames) != 1 {
		t.Errorf("last: %d", len(frames))
	}

	// cas
	_, out = call(t, m.URL, "xs_cas_post", `{"content":"payload"}`)
	h, _ := out["hash"].(string)
	if !strings.HasPrefix(h, "sha256-") {
		t.Fatalf("%v", out)
	}
	if _, out = call(t, m.URL, "xs_cas_get", `{"hash":"`+h+`"}`); out["content"] != "payload" {
		t.Errorf("%v", out)
	}

	// validate
	_, out = call(t, m.URL, "bagua_validate", `{"topic":"mcp"}`)
	if out["ok"] != true || out["checked"] != float64(2) {
		t.Errorf("%v", out)
	}
	call(t, m.URL, "xs_append", `{"topic":"mcp","trigram":"qian","guard":false}`)
	_, out = call(t, m.URL, "bagua_validate", `{"topic":"mcp"}`)
	if out["ok"] != false {
		t.Errorf("%v", out)
	}
}

func TestAuth(t *testing.T) {
	m, _ := setup(t, "s3cret")
	body := `{"jsonrpc":"2.0","id":1,"method":"ping"}`
	cases := []struct {
		name string
		url  string
		hdr  map[string]string
		want int
	}{
		{"none", m.URL, nil, 401},
		{"wrong bearer", m.URL, map[string]string{"Authorization": "Bearer nope"}, 401},
		{"wrong x-xs-token", m.URL, map[string]string{"X-Xs-Token": "nope"}, 401},
		{"wrong query", m.URL + "/?token=nope", nil, 401},
		{"empty bearer", m.URL, map[string]string{"Authorization": "Bearer "}, 401},
		{"bearer", m.URL, map[string]string{"Authorization": "Bearer s3cret"}, 200},
		{"bearer lowercase scheme", m.URL, map[string]string{"Authorization": "bearer s3cret"}, 200},
		{"x-xs-token", m.URL, map[string]string{"X-Xs-Token": "s3cret"}, 200},
		{"query", m.URL + "/?token=s3cret", nil, 200},
	}
	for _, c := range cases {
		if code, _ := post(t, c.url, body, c.hdr); code != c.want {
			t.Errorf("POST %s: %d want %d", c.name, code, c.want)
		}
	}
	// GET / info is protected too; healthz is open
	if r, _ := http.Get(m.URL + "/"); r.StatusCode != 401 {
		t.Errorf("GET / %d", r.StatusCode)
	}
	if r, _ := http.Get(m.URL + "/?token=s3cret"); r.StatusCode != 200 {
		t.Errorf("GET / with token %d", r.StatusCode)
	}
	if r, _ := http.Get(m.URL + "/healthz"); r.StatusCode != 200 {
		t.Errorf("healthz %d", r.StatusCode)
	}
}

func TestNoTokenMeansOpenAndInfo(t *testing.T) {
	m, _ := setup(t, "")
	if code, _ := post(t, m.URL, `{"jsonrpc":"2.0","id":1,"method":"ping"}`, nil); code != 200 {
		t.Error(code)
	}
	r, _ := http.Get(m.URL + "/")
	b, _ := io.ReadAll(r.Body)
	var info map[string]any
	if json.Unmarshal(b, &info) != nil || info["name"] != "xs-bagua" || len(info["tools"].([]any)) != 8 {
		t.Errorf("%s", b)
	}
	if r, _ := http.Get(m.URL + "/healthz"); r.StatusCode != 200 {
		t.Error("healthz")
	}
	if r, _ := http.Get(m.URL + "/nope"); r.StatusCode != 404 {
		t.Error("404")
	}
	req, _ := http.NewRequest("PUT", m.URL+"/", nil)
	if r, _ := http.DefaultClient.Do(req); r.StatusCode != 405 {
		t.Error("405")
	}
}
