package app_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/shaoyanji/xs-bagua/app"
	"github.com/shaoyanji/xs-bagua/bagua"
	"github.com/shaoyanji/xs-bagua/internal/fakexs"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

func setup(t *testing.T) (*xsclient.Client, *fakexs.Server) {
	t.Helper()
	fx := fakexs.New()
	ts := httptest.NewServer(fx.Handler())
	t.Cleanup(ts.Close)
	c, _ := xsclient.New(ts.URL)
	return c, fx
}

func TestBuildMeta(t *testing.T) {
	env, _ := bagua.Build(bagua.Spec{Trigram: "kun"})
	m, err := app.BuildMeta(map[string]any{"a": 1}, env)
	if err != nil || m["a"] != 1 || m["tag"] != env.Tag() || m["bagua"] == nil {
		t.Fatalf("%v %v", m, err)
	}
	for _, k := range []string{"bagua", "tag"} {
		if _, err := app.BuildMeta(map[string]any{k: 1}, env); err == nil {
			t.Errorf("%s accepted", k)
		}
	}
}

func TestAppendStoresEnvelopeAndTag(t *testing.T) {
	c, _ := setup(t)
	res, err := app.Append(context.Background(), c, app.AppendRequest{
		Topic: "log", Body: []byte("x"), Meta: map[string]any{"u": "v"}, TTL: "forever",
		Bagua: bagua.Spec{Trigram: "li", Provenance: "f.go:3", EvidenceTier: "test", Holds: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Tag != "[bagua:li:101:5:evidenced-policy:ground]" || res.Bagua.Byte != 5+8+128 {
		t.Errorf("%+v", res)
	}
	got, err := c.Get(context.Background(), res.Frame.ID)
	if err != nil {
		t.Fatal(err)
	}
	a := app.Annotate(got)
	if a.Advisory != "" || a.Bagua != res.Bagua || a.Tag != res.Tag {
		t.Errorf("%+v", a)
	}
	var meta map[string]any
	json.Unmarshal(got.Meta, &meta)
	if meta["tag"] != res.Tag || meta["u"] != "v" {
		t.Errorf("%v", meta)
	}
}

func TestAppendGuard(t *testing.T) {
	c, fx := setup(t)
	ctx := context.Background()
	ap := func(s bagua.Spec) error {
		_, err := app.Append(ctx, c, app.AppendRequest{Topic: "t", Bagua: s, Guard: true})
		return err
	}
	var ge *bagua.GuardError
	if err := ap(bagua.Spec{Trigram: "qian"}); !errors.As(err, &ge) || ge.Violations[0].Rule != "qian-requires-prior-li-or-dui" {
		t.Fatalf("%v", err)
	}
	if fx.FrameCount() != 0 {
		t.Error("rejected frame was written")
	}
	for _, s := range []bagua.Spec{{Trigram: "li", Provenance: "p"}, {Trigram: "kan", Gap: "g"}} {
		if err := ap(s); err != nil {
			t.Fatal(err)
		}
	}
	if err := ap(bagua.Spec{Trigram: "qian"}); !errors.As(err, &ge) || !strings.Contains(err.Error(), "qian-blocked-by-kan") {
		t.Fatalf("%v", err)
	}
	if err := ap(bagua.Spec{Trigram: "gen", StopReason: "halt"}); err != nil {
		t.Fatal(err)
	}
	if err := ap(bagua.Spec{Trigram: "qian"}); err != nil {
		t.Fatalf("qian after gen: %v", err)
	}
	// without Guard, a violating posture is stored
	if _, err := app.Append(ctx, c, app.AppendRequest{Topic: "other", Bagua: bagua.Spec{Trigram: "li"}}); err != nil {
		t.Errorf("unguarded append: %v", err)
	}
}

func TestAppendValidation(t *testing.T) {
	c, fx := setup(t)
	for _, r := range []app.AppendRequest{
		{Topic: "bad..t", Bagua: bagua.Spec{Trigram: "kun"}},
		{Topic: "t", Bagua: bagua.Spec{Trigram: "nope"}},
		{Topic: "t", Meta: map[string]any{"bagua": 1}, Bagua: bagua.Spec{Trigram: "kun"}},
	} {
		if _, err := app.Append(context.Background(), c, r); err == nil {
			t.Errorf("%+v accepted", r)
		}
	}
	if len(fx.Requests()) != 0 {
		t.Error("network used for invalid input")
	}
}

func TestUngroundedFramesReportedNotDropped(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	c.Append(ctx, "t", []byte("x"), map[string]any{"other": 1}, "")
	c.Append(ctx, "t", []byte("y"), nil, "")
	app.Append(ctx, c, app.AppendRequest{Topic: "t", Bagua: bagua.Spec{Trigram: "kan", Gap: "g"}})
	fs, _ := c.CatAll(ctx, xsclient.CatOptions{})
	as := app.AnnotateAll(fs)
	if len(as) != 3 {
		t.Fatalf("dropped frames: %d", len(as))
	}
	if as[0].Bagua.Trigram != "kun" || as[0].Advisory == "" || as[1].Bagua.Trigram != "kun" || as[2].Bagua.Trigram != "kan" || as[2].Advisory != "" {
		t.Errorf("%+v", as)
	}
	b, _ := json.Marshal(as[0])
	if !strings.Contains(string(b), `"advisory"`) || !strings.Contains(string(b), `"id"`) {
		t.Errorf("%s", b)
	}
}

func TestValidate(t *testing.T) {
	c, _ := setup(t)
	ctx := context.Background()
	rep, err := app.Validate(ctx, c, "t", 0)
	if err != nil || !rep.OK || rep.Frames != 0 {
		t.Fatalf("%+v %v", rep, err)
	}
	// write violating history without guard
	var ids []string
	for _, s := range []bagua.Spec{{Trigram: "kan", Gap: "g"}, {Trigram: "qian"}, {Trigram: "li", Provenance: "p"}, {Trigram: "qian"}} {
		r, err := app.Append(ctx, c, app.AppendRequest{Topic: "t", Bagua: s})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, r.Frame.ID)
	}
	c.Append(ctx, "t", nil, nil, "") // ungrounded
	rep, err = app.Validate(ctx, c, "t", 50)
	if err != nil {
		t.Fatal(err)
	}
	if rep.OK || rep.Checked != 4 || rep.Ungrounded != 1 || rep.Frames != 5 || len(rep.Violations) != 2 {
		t.Fatalf("%+v", rep)
	}
	for _, v := range rep.Violations {
		if v.ID != ids[1] {
			t.Errorf("violation id %s want %s", v.ID, ids[1])
		}
	}
	// limit window excludes the bad frame
	rep, _ = app.Validate(ctx, c, "t", 3)
	if !rep.OK {
		t.Errorf("%+v", rep)
	}
	if _, err := app.Validate(ctx, c, "", 5); err == nil {
		t.Error("empty topic")
	}
}

func TestParseMeta(t *testing.T) {
	if m, err := app.ParseMeta(""); m != nil || err != nil {
		t.Error("empty")
	}
	if m, err := app.ParseMeta(`{"a":1}`); err != nil || m["a"] != float64(1) {
		t.Error("object")
	}
	for _, bad := range []string{`[1]`, `"x"`, `{`, `null`} {
		if _, err := app.ParseMeta(bad); err == nil {
			t.Errorf("%s accepted", bad)
		}
	}
}
