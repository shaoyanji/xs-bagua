package bagua

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTableMatchesSpec(t *testing.T) {
	want := map[string]struct {
		bits string
		code int
	}{"qian": {"111", 7}, "dui": {"110", 6}, "li": {"101", 5}, "zhen": {"100", 4}, "xun": {"011", 3}, "kan": {"010", 2}, "gen": {"001", 1}, "kun": {"000", 0}}
	if len(Trigrams) != 8 {
		t.Fatalf("got %d trigrams", len(Trigrams))
	}
	for _, tr := range Trigrams {
		w := want[tr.Name]
		if tr.Bits != w.bits || tr.Code != w.code {
			t.Errorf("%s: %s/%d", tr.Name, tr.Bits, tr.Code)
		}
		// bits string is policy,ontology,epistemics
		got := int(tr.Bits[0]-'0')*4 + int(tr.Bits[1]-'0')*2 + int(tr.Bits[2]-'0')
		if got != tr.Code {
			t.Errorf("%s: bits %s do not encode code %d", tr.Name, tr.Bits, tr.Code)
		}
	}
}

func TestLookup(t *testing.T) {
	for _, in := range []string{"li", "LI", " li ", "☲"} {
		if tr, ok := Lookup(in); !ok || tr.Name != "li" {
			t.Errorf("Lookup(%q) = %v %v", in, tr, ok)
		}
	}
	if _, ok := Lookup("bogus"); ok {
		t.Error("bogus found")
	}
}

func TestOracleByte(t *testing.T) {
	cases := []struct {
		code, rank int
		p, h       bool
		want       int
	}{{5, 0, false, false, 5}, {5, 0, true, true, 197}, {7, 7, true, true, 255}, {0, 1, false, false, 8}, {2, 3, false, true, 154}}
	for _, c := range cases {
		if got := OracleByte(c.code, c.rank, c.p, c.h); got != c.want {
			t.Errorf("%+v = %d", c, got)
		}
	}
}

func TestBuildAndTag(t *testing.T) {
	e, err := Build(Spec{Trigram: "li", EvidenceTier: "eval", ParetoParity: true, Holds: true, Provenance: "x.go:1"})
	if err != nil {
		t.Fatal(err)
	}
	if e.Tag() != "[bagua:li:101:5:evidenced-policy:ground]" {
		t.Errorf("tag %s", e.Tag())
	}
	if e.Byte != 197 || e.V != 1 || e.EvidenceRank != 0 {
		t.Errorf("%+v", e)
	}
	if err := Verify(e); err != nil {
		t.Error(err)
	}
	b, _ := json.Marshal(e)
	for _, k := range []string{`"v":1`, `"trigram":"li"`, `"bits":"101"`, `"code":5`, `"meaning":"evidenced-policy"`, `"act":"ground"`, `"evidence_tier":"eval"`, `"evidence_rank":0`, `"pareto_parity":true`, `"holds":true`, `"byte":197`} {
		if !strings.Contains(string(b), k) {
			t.Errorf("json missing %s: %s", k, b)
		}
	}
	if got := ParseTags(e.Tag()); len(got) != 1 || got[0].Name != "li" {
		t.Errorf("ParseTags %v", got)
	}
	if got := ParseTags("[bagua:li:101:4:evidenced-policy:ground]"); len(got) != 0 {
		t.Error("mismatched tag accepted")
	}
}

func TestBuildErrors(t *testing.T) {
	for name, s := range map[string]Spec{
		"unknown trigram": {Trigram: "x"},
		"unknown tier":    {Trigram: "li", EvidenceTier: "gold"},
		"no-ontology":     {Trigram: "kan", NoOntology: true},
		"no-policy":       {Trigram: "zhen", NoPolicy: true},
	} {
		if _, err := Build(s); err == nil {
			t.Errorf("%s: want error", name)
		}
	}
	if _, err := Build(Spec{Trigram: "dui", NoOntology: true}); err == nil {
		t.Error("dui (110) has the ontology bit; no-ontology must conflict")
	}
	for _, s := range []Spec{{Trigram: "li", NoOntology: true}, {Trigram: "zhen", NoOntology: true}, {Trigram: "kan", NoPolicy: true}, {Trigram: "gen", NoOntology: true, NoPolicy: true}} {
		if _, err := Build(s); err != nil {
			t.Errorf("%+v: %v", s, err)
		}
	}
}

func TestStaleDowngrade(t *testing.T) {
	e, err := Build(Spec{Trigram: "qian", Stale: true})
	if err != nil || e.Trigram != "kan" || e.Gap == "" || !e.Stale {
		t.Fatalf("%+v %v", e, err)
	}
}

func TestVerifyDetectsTampering(t *testing.T) {
	e, _ := Build(Spec{Trigram: "dui", TargetRef: "a"})
	bad := e
	bad.Byte++
	if Verify(bad) == nil {
		t.Error("byte tamper")
	}
	bad = e
	bad.Code = 1
	if Verify(bad) == nil {
		t.Error("code tamper")
	}
	bad = e
	bad.V = 2
	if Verify(bad) == nil {
		t.Error("version")
	}
	bad = e
	bad.EvidenceRank = 3
	if Verify(bad) == nil {
		t.Error("rank")
	}
}

func TestExtract(t *testing.T) {
	e, _ := Build(Spec{Trigram: "xun", Blocker: "dep"})
	good, _ := json.Marshal(map[string]any{"bagua": e, "x": 1})
	got, adv := Extract(good)
	if adv != "" || got.Trigram != "xun" || got.Blocker != "dep" {
		t.Errorf("%+v %q", got, adv)
	}
	for name, in := range map[string]string{
		"empty": "", "null": "null", "array": "[]", "no key": `{"a":1}`,
		"bad type": `{"bagua":"x"}`, "bad byte": `{"bagua":{"v":1,"trigram":"li","bits":"101","code":5,"meaning":"evidenced-policy","act":"ground","evidence_tier":"none","evidence_rank":7,"byte":1}}`,
	} {
		got, adv := Extract(json.RawMessage(in))
		if adv == "" || got.Trigram != "kun" || got.Byte != OracleByte(0, 7, false, false) {
			t.Errorf("%s: %+v %q", name, got, adv)
		}
	}
}

func env(t *testing.T, s Spec) Envelope {
	t.Helper()
	e, err := Build(s)
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func rules(vs []Violation) string {
	var r []string
	for _, v := range vs {
		r = append(r, v.Rule)
	}
	return strings.Join(r, ",")
}

// Guard accept/reject for every trigram.
func TestGuardEveryTrigram(t *testing.T) {
	li := Spec{Trigram: "li", Provenance: "out.txt:1"}
	dui := Spec{Trigram: "dui", TargetRef: "HEAD"}
	kan := Spec{Trigram: "kan", Gap: "unknown"}
	xun := Spec{Trigram: "xun", Blocker: "dep"}
	tests := []struct {
		name   string
		window []Spec
		cand   Spec
		want   string // "" = accept
	}{
		{"kun accepted", nil, Spec{Trigram: "kun"}, ""},
		{"kun accepted under kan", []Spec{kan}, Spec{Trigram: "kun"}, ""},
		{"gen accepted", nil, Spec{Trigram: "gen", StopReason: "done"}, ""},
		{"gen needs reason", nil, Spec{Trigram: "gen"}, "gen-requires-stop-reason"},
		{"dui accepted", nil, dui, ""},
		{"dui needs target", nil, Spec{Trigram: "dui"}, "dui-requires-target-ref"},
		{"li accepted", nil, li, ""},
		{"li needs provenance", nil, Spec{Trigram: "li"}, "li-requires-provenance"},
		{"kan accepted", nil, kan, ""},
		{"kan needs gap", nil, Spec{Trigram: "kan"}, "kan-requires-gap"},
		{"xun accepted", nil, xun, ""},
		{"xun needs blocker", nil, Spec{Trigram: "xun"}, "xun-requires-blocker"},
		{"zhen after li", []Spec{li}, Spec{Trigram: "zhen"}, ""},
		{"zhen dry-run alone", nil, Spec{Trigram: "zhen", DryRun: true}, ""},
		{"zhen after recorded dry-run", []Spec{{Trigram: "kun", DryRun: true}}, Spec{Trigram: "zhen"}, ""},
		{"zhen needs li or dry-run", nil, Spec{Trigram: "zhen"}, "zhen-requires-li-or-dry-run"},
		{"zhen blocked by kan", []Spec{li, kan}, Spec{Trigram: "zhen"}, "zhen-blocked-by-kan"},
		{"zhen dry-run under kan", []Spec{li, kan}, Spec{Trigram: "zhen", DryRun: true}, ""},
		{"zhen after kan cleared by li", []Spec{kan, li}, Spec{Trigram: "zhen"}, ""},
		{"qian after li", []Spec{li}, Spec{Trigram: "qian"}, ""},
		{"qian after dui", []Spec{dui}, Spec{Trigram: "qian"}, ""},
		{"qian without li/dui", nil, Spec{Trigram: "qian"}, "qian-requires-prior-li-or-dui"},
		{"qian blocked by kan", []Spec{li, kan}, Spec{Trigram: "qian"}, "qian-blocked-by-kan"},
		{"qian blocked by xun", []Spec{li, xun}, Spec{Trigram: "qian"}, "qian-blocked-by-xun"},
		{"qian after kan cleared by gen", []Spec{li, kan, {Trigram: "gen", StopReason: "x"}}, Spec{Trigram: "qian"}, ""},
		{"li without provenance does not clear kan", []Spec{kan}, Spec{Trigram: "li"}, "li-requires-provenance"},
		{"qian after xun cleared by li", []Spec{xun, li}, Spec{Trigram: "qian"}, ""},
		{"stale blocks qian", []Spec{li, {Trigram: "li", Provenance: "p", Stale: true}}, Spec{Trigram: "qian"}, "qian-blocked-by-kan,stale-requires-dui"},
		{"dui after stale unblocks", []Spec{li, {Trigram: "kan", Stale: true}, {Trigram: "li", Provenance: "p"}, dui}, Spec{Trigram: "qian"}, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var st State
			for _, w := range tc.window {
				st.Apply(env(t, w))
			}
			if got := rules(Check(st, env(t, tc.cand))); got != tc.want {
				t.Errorf("violations %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCheckUnknownTrigram(t *testing.T) {
	if got := rules(Check(State{}, Envelope{Trigram: "zzz"})); got != "unknown-trigram" {
		t.Error(got)
	}
}

func TestReplayIndexesViolations(t *testing.T) {
	win := []Envelope{
		env(t, Spec{Trigram: "kan", Gap: "g"}),
		env(t, Spec{Trigram: "qian"}),
		env(t, Spec{Trigram: "li", Provenance: "p"}),
		env(t, Spec{Trigram: "qian"}),
	}
	st, vs := Replay(win)
	if len(vs) != 2 || vs[0].Index != 1 || vs[1].Index != 1 {
		t.Fatalf("%+v", vs)
	}
	if rules(vs) != "qian-requires-prior-li-or-dui,qian-blocked-by-kan" {
		t.Error(rules(vs))
	}
	if st.KanActive {
		t.Error("kan should be cleared by li")
	}
}

func TestGuardError(t *testing.T) {
	err := &GuardError{Violations: []Violation{{Rule: "a", Message: "m"}}}
	if !strings.Contains(err.Error(), "a: m") {
		t.Error(err)
	}
}

func TestFanin(t *testing.T) {
	cases := []struct {
		in   []string
		want string
	}{
		{[]string{"qian", "li", "gen"}, "gen"},
		{[]string{"qian", "kan", "xun"}, "xun"},
		{[]string{"li", "kan"}, "kan"},
		{[]string{"zhen", "dui"}, "dui"},
		{[]string{"li", "qian"}, "li"},
		{[]string{"kun", "qian"}, "qian"},
		{[]string{"KUN"}, "kun"},
		{[]string{"bogus"}, ""},
		{nil, ""},
	}
	for _, c := range cases {
		if got := Fanin(c.in); got != c.want {
			t.Errorf("%v = %q want %q", c.in, got, c.want)
		}
	}
}
