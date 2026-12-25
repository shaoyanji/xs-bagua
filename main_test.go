package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shaoyanji/xs-bagua/internal/fakexs"
)

func runCLI(t *testing.T, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), args, strings.NewReader(stdin), &out, &errb)
	return code, out.String(), errb.String()
}

func store(t *testing.T) (string, *fakexs.Server) {
	fx := fakexs.New()
	ts := httptest.NewServer(fx.Handler())
	t.Cleanup(ts.Close)
	return ts.URL, fx
}

func TestVersionAndExplain(t *testing.T) {
	if code, out, _ := runCLI(t, "", "version"); code != 0 || !strings.Contains(out, "xs-bagua") {
		t.Error(out)
	}
	code, out, _ := runCLI(t, "", "explain")
	if code != 0 {
		t.Fatal(code)
	}
	for _, s := range []string{"qian", "kun", "oracle byte", "gen > xun > kan > dui > zhen > li > qian > kun"} {
		if !strings.Contains(out, s) {
			t.Errorf("explain lacks %q", s)
		}
	}
	if code, _, _ := runCLI(t, ""); code != 1 {
		t.Error("no args")
	}
	if code, _, e := runCLI(t, "", "bogus"); code != 1 || !strings.Contains(e, "unknown command") {
		t.Error(e)
	}
}

func TestParseInterspersed(t *testing.T) {
	fs := newFS("x", &bytes.Buffer{})
	b := fs.Bool("a", false, "")
	s := fs.String("s", "", "")
	pos, err := parse(fs, []string{"p1", "-a", "p2", "--s=v", "p3"})
	if err != nil || !*b || *s != "v" || strings.Join(pos, ",") != "p1,p2,p3" {
		t.Errorf("%v %v %v %v", pos, err, *b, *s)
	}
}

func TestAppendCatLastGetFlow(t *testing.T) {
	addr, fx := store(t)
	code, out, e := runCLI(t, "", "append", addr, "demo", "--trigram", "li", "--provenance", "x:1",
		"--evidence-tier", "eval", "--holds", "--pareto-parity=true", "--meta", `{"k":"v"}`, "--ttl", "forever", "--body", "hello", "--guard")
	if code != 0 {
		t.Fatalf("%d %s", code, e)
	}
	if !strings.Contains(out, "[bagua:li:101:5:evidenced-policy:ground]") || !strings.Contains(out, "byte=197") {
		t.Errorf("%s", out)
	}
	id := strings.Fields(out)[0]
	r := fx.Requests()
	post := r[len(r)-1]
	if post.Path != "/append/demo" || post.Query != "ttl=forever" || string(post.Body) != "hello" {
		t.Errorf("%+v", post)
	}

	// untagged frame
	code, _, _ = runCLI(t, "", "append", addr, "demo", "--trigram", "kun", "--body-file", "-")
	if code != 0 {
		t.Fatal(code)
	}

	code, out, _ = runCLI(t, "", "cat", addr, "--topic", "demo", "--last", "5", "--limit", "9")
	if code != 0 || strings.Count(out, "\n") != 2 || !strings.Contains(out, "[bagua:li:") || !strings.Contains(out, "[bagua:kun:") {
		t.Errorf("%d %s", code, out)
	}
	if q := fx.LastReq().Query; !strings.Contains(q, "last=5") || !strings.Contains(q, "limit=9") || !strings.Contains(q, "topic=demo") {
		t.Errorf("query %s", q)
	}
	code, out, _ = runCLI(t, "", "cat", addr, "--json")
	if code != 0 {
		t.Fatal(code)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var m map[string]any
	if len(lines) != 2 || json.Unmarshal([]byte(lines[0]), &m) != nil || m["bagua"] == nil || m["id"] != id {
		t.Errorf("%s", out)
	}
	code, out, _ = runCLI(t, "", "last", addr, "demo")
	if code != 0 || !strings.Contains(out, `"topic":"demo"`) {
		t.Errorf("%s", out)
	}
	code, out, _ = runCLI(t, "", "get", addr, id)
	if code != 0 || !strings.Contains(out, id) {
		t.Errorf("%s", out)
	}
	if code, _, _ = runCLI(t, "", "get", addr, "0000000000000000000009999"); code != 1 {
		t.Error("missing get")
	}
}

func TestAppendUsageErrors(t *testing.T) {
	addr, fx := store(t)
	for _, args := range [][]string{
		{"append", addr, "t"},                          // no trigram
		{"append", addr, "--trigram", "kun"},           // no topic
		{"append", addr, "t", "--trigram", "nope"},     // bad trigram
		{"append", addr, "bad..t", "--trigram", "kun"}, // bad topic
		{"append", addr, "t", "--trigram", "kun", "--meta", "[]"},
		{"append", addr, "t", "--trigram", "dui", "--no-ontology", "--target-ref", "x"},
		{"append", addr, "t", "--trigram", "kun", "--body", "a", "--body-file", "-"},
	} {
		if code, _, _ := runCLI(t, "", args...); code != 1 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if fx.FrameCount() != 0 {
		t.Error("wrote on error")
	}
}

func TestGuardExitCode2(t *testing.T) {
	addr, fx := store(t)
	code, _, e := runCLI(t, "", "append", addr, "g", "--trigram", "qian", "--guard")
	if code != 2 || !strings.Contains(e, "qian-requires-prior-li-or-dui") {
		t.Errorf("%d %s", code, e)
	}
	code, _, e = runCLI(t, "", "append", addr, "g", "--trigram", "xun", "--guard")
	if code != 2 || !strings.Contains(e, "xun-requires-blocker") {
		t.Errorf("%d %s", code, e)
	}
	if fx.FrameCount() != 0 {
		t.Error("guarded append wrote")
	}
	for _, args := range [][]string{
		{"--trigram", "li", "--provenance", "p"}, {"--trigram", "kan", "--gap", "g"},
	} {
		runCLI(t, "", append([]string{"append", addr, "g"}, args...)...)
	}
	code, _, e = runCLI(t, "", "append", addr, "g", "--trigram", "qian", "--guard")
	if code != 2 || !strings.Contains(e, "qian-blocked-by-kan") {
		t.Errorf("%d %s", code, e)
	}
	// validate: clean so far
	if code, out, _ := runCLI(t, "", "validate", addr, "g", "--limit", "10"); code != 0 || !strings.Contains(out, "violations=0") {
		t.Errorf("%d %s", code, out)
	}
	// unguarded violation is stored, then validate exits 2
	runCLI(t, "", "append", addr, "g", "--trigram", "qian")
	code, out, e := runCLI(t, "", "validate", addr, "g")
	if code != 2 || !strings.Contains(out, "qian-blocked-by-kan") || !strings.Contains(e, "guard violation") {
		t.Errorf("%d %s %s", code, out, e)
	}
}

func TestCASCommands(t *testing.T) {
	addr, _ := store(t)
	f := filepath.Join(t.TempDir(), "f.txt")
	os.WriteFile(f, []byte("file body"), 0o600)
	code, out, _ := runCLI(t, "", "cas-post", addr, f)
	h := strings.TrimSpace(out)
	if code != 0 || !strings.HasPrefix(h, "sha256-") {
		t.Fatalf("%d %q", code, out)
	}
	if code, out, _ = runCLI(t, "", "cas", addr, h); code != 0 || out != "file body" {
		t.Errorf("%d %q", code, out)
	}
	if code, out, _ = runCLI(t, "stdin body", "cas-post", addr, "-"); code != 0 || !strings.HasPrefix(out, "sha256-") {
		t.Errorf("%d %q", code, out)
	}
	if code, _, _ = runCLI(t, "", "cas-post", addr, "/no/such/file"); code != 1 {
		t.Error("missing file")
	}
}

func TestDeleteNeedsFlag(t *testing.T) {
	addr, fx := store(t)
	_, out, _ := runCLI(t, "", "append", addr, "d", "--trigram", "kun")
	id := strings.Fields(out)[0]
	n := len(fx.Requests())
	code, _, e := runCLI(t, "", "delete", addr, id)
	if code != 1 || !strings.Contains(e, "delete refused") || len(fx.Requests()) != n || fx.FrameCount() != 1 {
		t.Errorf("%d %s", code, e)
	}
	if code, _, _ = runCLI(t, "", "delete", addr, id, "--allow-delete"); code != 0 || fx.FrameCount() != 0 {
		t.Error("allowed delete failed")
	}
}

func TestServeRejectsBadArgs(t *testing.T) {
	if code, _, _ := runCLI(t, "", "serve", "extra"); code != 1 {
		t.Error("positional accepted")
	}
	t.Setenv("XS_ADDR", "")
	if code, _, e := runCLI(t, "", "serve", "--addr", "127.0.0.1:0"); code != 1 || !strings.Contains(e, "no store address") {
		t.Errorf("%d %s", code, e)
	}
}

func TestServeStartsAndStops(t *testing.T) {
	addr, _ := store(t)
	ctx, cancel := context.WithCancel(context.Background())
	var out, errb syncBuf
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"serve", "--addr", "127.0.0.1:0", "--xs", addr, "--token", "t"}, strings.NewReader(""), &out, &errb)
	}()
	for i := 0; i < 200 && !strings.Contains(out.String(), "serving"); i++ {
		sleep()
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("exit %d %s", code, errb.String())
	}
	if !strings.Contains(out.String(), "auth on") {
		t.Errorf("%s", out.String())
	}
}
