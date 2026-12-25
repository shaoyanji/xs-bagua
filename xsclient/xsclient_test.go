package xsclient_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shaoyanji/xs-bagua/internal/fakexs"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

func setup(t *testing.T) (*xsclient.Client, *fakexs.Server) {
	t.Helper()
	fx := fakexs.New()
	ts := httptest.NewServer(fx.Handler())
	t.Cleanup(ts.Close)
	c, err := xsclient.New(ts.URL)
	if err != nil {
		t.Fatal(err)
	}
	return c, fx
}

func TestParseAddr(t *testing.T) {
	t.Setenv("XS_ADDR", "10.0.0.1:9")
	cases := []struct{ in, unix, base string }{
		{"./store/sock", "./store/sock", "http://xs"},
		{"/run/xs.sock", "/run/xs.sock", "http://xs"},
		{"xs.sock", "xs.sock", "http://xs"},
		{"unix:///tmp/s", "/tmp/s", "http://xs"},
		{"http://h:1/", "", "http://h:1"},
		{"https://h", "", "https://h"},
		{"h:80", "", "http://h:80"},
		{"", "", "http://10.0.0.1:9"},
		{"-", "", "http://10.0.0.1:9"},
	}
	for _, c := range cases {
		got, err := xsclient.ParseAddr(c.in)
		if err != nil || got.Unix != c.unix || got.Base != c.base {
			t.Errorf("%q -> %+v %v", c.in, got, err)
		}
	}
	t.Setenv("XS_ADDR", "")
	for _, bad := range []string{"", "unix://", "plain"} {
		if _, err := xsclient.ParseAddr(bad); err == nil {
			t.Errorf("%q should fail", bad)
		}
	}
}

func TestValidTopic(t *testing.T) {
	ok := []string{"a", "_a", "A1", "a.b", "a-b_c.d", strings.Repeat("a", 255), "xs.pulse"}
	bad := []string{"", "1a", "-a", ".a", "a..b", "a.", "a b", "a/b", "é", strings.Repeat("a", 256), "a?x"}
	for _, s := range ok {
		if err := xsclient.ValidTopic(s); err != nil {
			t.Errorf("%q: %v", s, err)
		}
	}
	for _, s := range bad {
		if err := xsclient.ValidTopic(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
	if !xsclient.RuntimeOwned("xs.pulse") || xsclient.RuntimeOwned("xsx") || xsclient.RuntimeOwned("a.xs.b") {
		t.Error("RuntimeOwned")
	}
}

func TestValidTTLAndID(t *testing.T) {
	for _, s := range []string{"", "forever", "ephemeral", "time:5000", "last:3"} {
		if xsclient.ValidTTL(s) != nil {
			t.Error(s)
		}
	}
	for _, s := range []string{"time:", "last:x", "never", "time:1;x"} {
		if xsclient.ValidTTL(s) == nil {
			t.Error(s)
		}
	}
	if xsclient.ValidID("../x") == nil || xsclient.ValidID("") == nil || xsclient.ValidID("abc123") != nil {
		t.Error("ValidID")
	}
}

func TestCatOptionsQuery(t *testing.T) {
	q := xsclient.CatOptions{Follow: true, New: true, After: "a", From: "f", Limit: 5, Last: 2, Topic: "t.*", WithTimestamp: true}.Query()
	want := map[string]string{"follow": "true", "new": "true", "after": "a", "from": "f", "limit": "5", "last": "2", "topic": "t.*", "with-timestamp": "true"}
	for k, v := range want {
		if q.Get(k) != v {
			t.Errorf("%s=%q", k, q.Get(k))
		}
	}
	if got := (xsclient.CatOptions{Follow: true, FollowMS: 500}).Query().Get("follow"); got != "500" {
		t.Errorf("follow heartbeat %q", got)
	}
	if len((xsclient.CatOptions{}).Query()) != 0 {
		t.Error("zero options must send no params")
	}
}

func TestAppendMetaRoundTrip(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	f, err := c.Append(ctx, "notes.a", []byte("hello"), map[string]any{"k": "v", "n": 1}, "last:3")
	if err != nil {
		t.Fatal(err)
	}
	r := fx.LastReq()
	if r.Method != "POST" || r.Path != "/append/notes.a" || r.Query != "ttl=last%3A3" || string(r.Body) != "hello" {
		t.Errorf("%+v", r)
	}
	raw, err := base64.StdEncoding.DecodeString(r.Header.Get("xs-meta"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m["k"] != "v" {
		t.Errorf("xs-meta %s", raw)
	}
	var back map[string]any
	if err := json.Unmarshal(f.Meta, &back); err != nil || back["k"] != "v" || f.Topic != "notes.a" || f.ID == "" {
		t.Errorf("%+v", f)
	}
	// no meta -> no header
	if _, err := c.Append(ctx, "notes.a", nil, nil, ""); err != nil {
		t.Fatal(err)
	}
	if fx.LastReq().Header.Get("xs-meta") != "" {
		t.Error("xs-meta sent without meta")
	}
}

func TestAppendRejects(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	for _, tc := range []struct{ topic, ttl string }{{"a..b", ""}, {"a.", ""}, {"1x", ""}, {"xs.pulse", ""}, {"ok", "bad"}} {
		if _, err := c.Append(ctx, tc.topic, nil, nil, tc.ttl); err == nil {
			t.Errorf("%+v accepted", tc)
		}
	}
	if len(fx.Requests()) != 0 {
		t.Error("invalid appends must not reach the network")
	}
}

func TestCatQueryParamsAndFilter(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	var ids []string
	for _, tp := range []string{"a.x", "a.y", "b"} {
		f, _ := c.Append(ctx, tp, []byte("x"), nil, "")
		ids = append(ids, f.ID)
	}
	fs, err := c.CatAll(ctx, xsclient.CatOptions{Topic: "a.*", After: ids[0], Limit: 10, Last: 5, New: false})
	if err != nil || len(fs) != 1 || fs[0].Topic != "a.y" {
		t.Fatalf("%+v %v", fs, err)
	}
	r := fx.LastReq()
	if r.Method != "GET" || r.Path != "/" {
		t.Errorf("%+v", r)
	}
	for _, p := range []string{"topic=a.%2A", "after=" + ids[0], "limit=10", "last=5"} {
		if !strings.Contains(r.Query, p) {
			t.Errorf("query %q lacks %s", r.Query, p)
		}
	}
	if fs[0].Raw == nil {
		t.Error("Raw not kept")
	}
	all, _ := c.CatAll(ctx, xsclient.CatOptions{})
	if len(all) != 3 || fx.LastReq().Query != "" {
		t.Errorf("%d %q", len(all), fx.LastReq().Query)
	}
}

func TestCatSSE(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	c.Append(ctx, "s", []byte("1"), nil, "")
	c.Append(ctx, "s", []byte("2"), nil, "")
	fs, err := c.CatAll(ctx, xsclient.CatOptions{SSE: true})
	if err != nil || len(fs) != 2 {
		t.Fatalf("%v %v", fs, err)
	}
	if fx.LastReq().Header.Get("Accept") != "text/event-stream" {
		t.Error("Accept header")
	}
}

func TestCatStopsOnCallbackError(t *testing.T) {
	c, _ := setup(t)
	c.Append(context.Background(), "s", nil, nil, "")
	c.Append(context.Background(), "s", nil, nil, "")
	stop := errors.New("stop")
	n := 0
	err := c.Cat(context.Background(), xsclient.CatOptions{}, func(xsclient.Frame) error { n++; return stop })
	if !errors.Is(err, stop) || n != 1 {
		t.Errorf("%v %d", err, n)
	}
}

func TestLastGetCAS(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	if fs, err := c.Last(ctx, "", 0); err != nil || len(fs) != 0 {
		t.Errorf("empty store: %v %v", fs, err)
	}
	var first xsclient.Frame
	for i, tp := range []string{"t", "u", "t"} {
		f, _ := c.Append(ctx, tp, []byte{byte('a' + i)}, nil, "")
		if i == 0 {
			first = f
		}
	}
	fs, err := c.Last(ctx, "t", 2)
	if err != nil || len(fs) != 2 || fs[0].ID >= fs[1].ID {
		t.Fatalf("%+v %v", fs, err)
	}
	if r := fx.LastReq(); r.Path != "/last/t" || r.Query != "last=2" {
		t.Errorf("%+v", r)
	}
	one, _ := c.Last(ctx, "", 0)
	if len(one) != 1 || one[0].Topic != "t" || fx.LastReq().Path != "/last" {
		t.Errorf("%+v", one)
	}
	if _, err := c.Last(ctx, "bad..topic", 1); err == nil {
		t.Error("topic not validated")
	}

	g, err := c.Get(ctx, first.ID)
	if err != nil || g.ID != first.ID {
		t.Fatalf("%+v %v", g, err)
	}
	if _, err := c.Get(ctx, "0000000000000000000009999"); !errors.Is(err, xsclient.ErrNotFound) {
		t.Errorf("want ErrNotFound, got %v", err)
	}
	if _, err := c.Get(ctx, "../etc"); err == nil {
		t.Error("bad id accepted")
	}

	h, err := c.CASPost(ctx, []byte("blob"))
	if err != nil || !strings.HasPrefix(h, "sha256-") {
		t.Fatalf("%q %v", h, err)
	}
	b, err := c.CASGet(ctx, h)
	if err != nil || string(b) != "blob" {
		t.Errorf("%q %v", b, err)
	}
	if _, err := c.CASGet(ctx, "nope"); !errors.Is(err, xsclient.ErrNotFound) {
		t.Error(err)
	}
	if _, err := c.CASGet(ctx, "a/b"); err == nil {
		t.Error("bad hash accepted")
	}
	if v, err := c.Version(ctx); err != nil || v != "0.0.0-fake" {
		t.Errorf("%q %v", v, err)
	}
}

func TestAppendBatch(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	fs, err := c.AppendBatch(ctx, []xsclient.BatchFrame{{Topic: "a", Meta: map[string]any{"x": 1}}, {Topic: "b", TTL: "forever"}})
	if err != nil || len(fs) != 2 {
		t.Fatalf("%v %v", fs, err)
	}
	r := fx.LastReq()
	if r.Path != "/append-batch" || r.Header.Get("Content-Type") != "application/x-ndjson" || strings.Count(string(r.Body), "\n") != 2 {
		t.Errorf("%+v", r)
	}
	big := make([]xsclient.BatchFrame, 1025)
	for i := range big {
		big[i].Topic = "a"
	}
	if _, err := c.AppendBatch(ctx, big); err == nil {
		t.Error("1025 accepted")
	}
	if _, err := c.AppendBatch(ctx, big[:1024]); err != nil {
		t.Errorf("1024 rejected: %v", err)
	}
	if _, err := c.AppendBatch(ctx, nil); err == nil {
		t.Error("empty accepted")
	}
	if _, err := c.AppendBatch(ctx, []xsclient.BatchFrame{{Topic: "a"}, {Topic: "x..y"}}); err == nil {
		t.Error("bad topic accepted")
	}
	if _, err := c.AppendBatch(ctx, []xsclient.BatchFrame{{Topic: "xs.lagged"}}); err == nil {
		t.Error("runtime topic accepted")
	}
}

func TestDeleteRefusedByDefault(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	f, _ := c.Append(ctx, "a", nil, nil, "")
	n := len(fx.Requests())
	if err := c.Delete(ctx, f.ID); !errors.Is(err, xsclient.ErrDeleteRefused) {
		t.Errorf("%v", err)
	}
	if len(fx.Requests()) != n {
		t.Error("a request was sent")
	}
	c.AllowDelete = true
	if err := c.Delete(ctx, f.ID); err != nil {
		t.Fatal(err)
	}
	if fx.LastReq().Method != "DELETE" || fx.FrameCount() != 0 {
		t.Error("not deleted")
	}
}

func TestStatusError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "boom", 500) }))
	defer ts.Close()
	c, _ := xsclient.New(ts.URL)
	_, err := c.Version(context.Background())
	var se *xsclient.StatusError
	if !errors.As(err, &se) || se.Code != 500 || !strings.Contains(err.Error(), "boom") {
		t.Errorf("%v", err)
	}
}

func TestUnixSocket(t *testing.T) {
	dir, err := os.MkdirTemp("", "xs")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	sock := filepath.Join(dir, "sock")
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Skipf("unix sockets unsupported: %v", err)
	}
	srv := &http.Server{Handler: fakexs.New().Handler()}
	go srv.Serve(ln)
	defer srv.Close()
	for _, addr := range []string{sock, "unix://" + sock} {
		c, err := xsclient.New(addr)
		if err != nil {
			t.Fatal(err)
		}
		f, err := c.Append(context.Background(), "u", []byte("x"), map[string]any{"a": 1}, "")
		if err != nil || f.Topic != "u" {
			t.Fatalf("%s: %+v %v", addr, f, err)
		}
		if v, err := c.Version(context.Background()); err != nil || v == "" {
			t.Errorf("%v %q", err, v)
		}
	}
}
