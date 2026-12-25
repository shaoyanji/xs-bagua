// Package bagua implements the Bagua epistemic envelope: the eight trigrams,
// the canonical tag line, the oracle byte and the JSON "bagua" object.
package bagua

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// Trigram describes one row of the trigram table.
// Code = bit0 epistemics + bit1 ontology + bit2 policy.
type Trigram struct {
	Glyph   string
	Name    string
	Bits    string
	Code    int
	Meaning string
	Act     string
}

// Trigrams is the canonical table, ordered qian..kun.
var Trigrams = []Trigram{
	{"☰", "qian", "111", 7, "full-triad-oracle", "synthesize"},
	{"☱", "dui", "110", 6, "structural-policy", "validate"},
	{"☲", "li", "101", 5, "evidenced-policy", "ground"},
	{"☳", "zhen", "100", 4, "policy-boundary", "act"},
	{"☴", "xun", "011", 3, "typed-claim", "tension"},
	{"☵", "kan", "010", 2, "ontology-only", "uncertainty"},
	{"☶", "gen", "001", 1, "epistemic-only", "halt"},
	{"☷", "kun", "000", 0, "ungrounded-prose", "eof"},
}

// Lookup finds a trigram by name (case-insensitive) or glyph.
func Lookup(s string) (Trigram, bool) {
	s = strings.TrimSpace(s)
	for _, t := range Trigrams {
		if strings.EqualFold(t.Name, s) || t.Glyph == s {
			return t, true
		}
	}
	return Trigram{}, false
}

// Evidence tiers and their ranks (lower is stronger). The rank occupies three
// bits of the oracle byte (rank*8), so it must stay within 0..7.
var tierRanks = map[string]int{
	"eval": 0, "test": 1, "source": 2, "doc": 3,
	"heuristic": 4, "hearsay": 5, "prose": 6, "none": 7,
}

// DefaultTier is used when no evidence tier is given (weakest claim).
const DefaultTier = "none"

// TierRank returns the rank for a tier name.
func TierRank(tier string) (int, bool) {
	r, ok := tierRanks[strings.ToLower(strings.TrimSpace(tier))]
	return r, ok
}

// OracleByte = code + evidence_rank*8 + (pareto_parity ? 64 : 0) + (holds ? 128 : 0).
func OracleByte(code, rank int, pareto, holds bool) int {
	b := code + rank*8
	if pareto {
		b += 64
	}
	if holds {
		b += 128
	}
	return b
}

// Envelope is the JSON object stored in xs-meta under "bagua". The trailing
// fields carry the guard inputs (blocker, gap, ...).
type Envelope struct {
	V            int    `json:"v"`
	Trigram      string `json:"trigram"`
	Bits         string `json:"bits"`
	Code         int    `json:"code"`
	Meaning      string `json:"meaning"`
	Act          string `json:"act"`
	EvidenceTier string `json:"evidence_tier"`
	EvidenceRank int    `json:"evidence_rank"`
	ParetoParity bool   `json:"pareto_parity"`
	Holds        bool   `json:"holds"`
	Byte         int    `json:"byte"`

	Blocker    string `json:"blocker,omitempty"`
	Gap        string `json:"gap,omitempty"`
	StopReason string `json:"stop_reason,omitempty"`
	TargetRef  string `json:"target_ref,omitempty"`
	Provenance string `json:"provenance,omitempty"`
	DryRun     bool   `json:"dry_run,omitempty"`
	Stale      bool   `json:"stale,omitempty"`
}

// Tag renders [bagua:<trigram>:<bits>:<code>:<meaning>:<act>].
func (e Envelope) Tag() string {
	return fmt.Sprintf("[bagua:%s:%s:%d:%s:%s]", e.Trigram, e.Bits, e.Code, e.Meaning, e.Act)
}

// Spec is the user-facing input from which an Envelope is built. JSON tags
// are used by the MCP tools.
type Spec struct {
	Trigram      string `json:"trigram"`
	Holds        bool   `json:"holds,omitempty"`
	EvidenceTier string `json:"evidence_tier,omitempty"`
	ParetoParity bool   `json:"pareto_parity,omitempty"`
	NoOntology   bool   `json:"no_ontology,omitempty"`
	NoPolicy     bool   `json:"no_policy,omitempty"`
	Blocker      string `json:"blocker,omitempty"`
	Gap          string `json:"gap,omitempty"`
	StopReason   string `json:"stop_reason,omitempty"`
	TargetRef    string `json:"target_ref,omitempty"`
	Provenance   string `json:"provenance,omitempty"`
	DryRun       bool   `json:"dry_run,omitempty"`
	Stale        bool   `json:"stale,omitempty"`
}

// Build validates a Spec and produces the canonical envelope.
// NoOntology/NoPolicy are assertions: they fail when the trigram includes
// that dimension. Stale downgrades the posture to kan (gap defaults to
// "stale ref/HEAD") and forces a later dui (see Check).
func Build(s Spec) (Envelope, error) {
	t, ok := Lookup(s.Trigram)
	if !ok {
		return Envelope{}, fmt.Errorf("unknown trigram %q", s.Trigram)
	}
	if s.NoOntology && t.Code&2 != 0 {
		return Envelope{}, fmt.Errorf("--no-ontology conflicts with trigram %s (%s has the ontology bit)", t.Name, t.Bits)
	}
	if s.NoPolicy && t.Code&4 != 0 {
		return Envelope{}, fmt.Errorf("--no-policy conflicts with trigram %s (%s has the policy bit)", t.Name, t.Bits)
	}
	tier := s.EvidenceTier
	if strings.TrimSpace(tier) == "" {
		tier = DefaultTier
	}
	tier = strings.ToLower(strings.TrimSpace(tier))
	rank, ok := TierRank(tier)
	if !ok {
		return Envelope{}, fmt.Errorf("unknown evidence tier %q (want eval|test|source|doc|heuristic|hearsay|prose|none)", s.EvidenceTier)
	}
	gap := s.Gap
	if s.Stale {
		t, _ = Lookup("kan")
		if gap == "" {
			gap = "stale ref/HEAD"
		}
	}
	return Envelope{
		V: 1, Trigram: t.Name, Bits: t.Bits, Code: t.Code, Meaning: t.Meaning, Act: t.Act,
		EvidenceTier: tier, EvidenceRank: rank, ParetoParity: s.ParetoParity, Holds: s.Holds,
		Byte:    OracleByte(t.Code, rank, s.ParetoParity, s.Holds),
		Blocker: s.Blocker, Gap: gap, StopReason: s.StopReason, TargetRef: s.TargetRef,
		Provenance: s.Provenance, DryRun: s.DryRun, Stale: s.Stale,
	}, nil
}

// Verify checks that an envelope is internally consistent, including the
// oracle byte.
func Verify(e Envelope) error {
	if e.V != 1 {
		return fmt.Errorf("unsupported bagua version %d", e.V)
	}
	t, ok := Lookup(e.Trigram)
	if !ok || t.Name != e.Trigram {
		return fmt.Errorf("unknown trigram %q", e.Trigram)
	}
	if e.Bits != t.Bits || e.Code != t.Code || e.Meaning != t.Meaning || e.Act != t.Act {
		return fmt.Errorf("fields do not match trigram %s", t.Name)
	}
	rank, ok := TierRank(e.EvidenceTier)
	if !ok || rank != e.EvidenceRank {
		return fmt.Errorf("evidence tier %q does not match rank %d", e.EvidenceTier, e.EvidenceRank)
	}
	if want := OracleByte(e.Code, e.EvidenceRank, e.ParetoParity, e.Holds); e.Byte != want {
		return fmt.Errorf("oracle byte %d, want %d", e.Byte, want)
	}
	return nil
}

// Ungrounded is the advisory envelope for frames that carry no (valid) bagua
// metadata: kun, never a semantic claim.
func Ungrounded() Envelope {
	e, _ := Build(Spec{Trigram: "kun"})
	return e
}

// Extract reads meta.bagua from a frame's meta JSON. When it is absent or
// invalid it returns the kun envelope and a non-empty advisory.
func Extract(meta json.RawMessage) (Envelope, string) {
	if len(meta) == 0 || string(meta) == "null" {
		return Ungrounded(), "no meta.bagua: ungrounded (kun)"
	}
	var m map[string]json.RawMessage
	if err := json.Unmarshal(meta, &m); err != nil {
		return Ungrounded(), "meta is not a JSON object: ungrounded (kun)"
	}
	raw, ok := m["bagua"]
	if !ok {
		return Ungrounded(), "no meta.bagua: ungrounded (kun)"
	}
	var e Envelope
	if err := json.Unmarshal(raw, &e); err != nil {
		return Ungrounded(), "invalid meta.bagua (" + err.Error() + "): ungrounded (kun)"
	}
	if err := Verify(e); err != nil {
		return Ungrounded(), "invalid meta.bagua (" + err.Error() + "): ungrounded (kun)"
	}
	return e, ""
}

var tagRe = regexp.MustCompile(`\[bagua:([a-z]+):([01]{3}):([0-7]):([a-z-]+):([a-z]+)\]`)

// ParseTags finds every canonical tag in text and checks each against the
// trigram table. Tags that do not match the table are skipped.
func ParseTags(text string) []Trigram {
	var out []Trigram
	for _, m := range tagRe.FindAllStringSubmatch(text, -1) {
		t, ok := Lookup(m[1])
		if !ok || t.Bits != m[2] || fmt.Sprint(t.Code) != m[3] || t.Meaning != m[4] || t.Act != m[5] {
			continue
		}
		out = append(out, t)
	}
	return out
}
