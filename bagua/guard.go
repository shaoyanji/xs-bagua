package bagua

import (
	"fmt"
	"strings"
)

// Violation names the guard rule that rejected a posture.
type Violation struct {
	Rule    string `json:"rule"`
	Message string `json:"message"`
	Index   int    `json:"index"` // position in the replayed window; -1 for a candidate
	ID      string `json:"id,omitempty"`
}

func (v Violation) String() string { return v.Rule + ": " + v.Message }

// GuardError is returned when a candidate breaks a guard rule.
type GuardError struct{ Violations []Violation }

func (g *GuardError) Error() string {
	parts := make([]string, len(g.Violations))
	for i, v := range g.Violations {
		parts[i] = v.String()
	}
	return "guard violation: " + strings.Join(parts, "; ")
}

// State is the posture state derived from the frames seen so far in a topic
// window (oldest to newest).
type State struct {
	KanActive   bool // kan open until li with provenance or gen
	XunActive   bool // xun open until li with provenance or gen
	NeedDui     bool // a stale ref forced dui; blocks qian and zhen until dui
	SeenLi      bool
	SeenLiOrDui bool
	SeenDryRun  bool
}

// Apply advances the state with an accepted (or recorded) envelope.
func (s *State) Apply(e Envelope) {
	switch e.Trigram {
	case "kan":
		s.KanActive = true
	case "xun":
		s.XunActive = true
	case "li":
		s.SeenLi, s.SeenLiOrDui = true, true
		if e.Provenance != "" {
			s.KanActive, s.XunActive = false, false
		}
	case "gen":
		s.KanActive, s.XunActive = false, false
	case "dui":
		s.SeenLiOrDui = true
		s.NeedDui = false
	}
	if e.Stale {
		s.NeedDui = true
	}
	if e.DryRun {
		s.SeenDryRun = true
	}
}

// Check evaluates a candidate against the state. It is pure.
func Check(s State, e Envelope) []Violation {
	var vs []Violation
	add := func(rule, msg string) { vs = append(vs, Violation{Rule: rule, Message: msg, Index: -1}) }
	switch e.Trigram {
	case "qian":
		if !s.SeenLiOrDui {
			add("qian-requires-prior-li-or-dui", "qian needs an earlier li or dui in the window")
		}
		if s.KanActive {
			add("qian-blocked-by-kan", "qian is blocked while kan is active; clear with li+provenance or gen")
		}
		if s.XunActive {
			add("qian-blocked-by-xun", "qian is blocked while xun is active; clear with li+provenance or gen")
		}
		if s.NeedDui {
			add("stale-requires-dui", "stale ref/HEAD forces dui before qian")
		}
	case "zhen":
		if s.KanActive && !e.DryRun {
			add("zhen-blocked-by-kan", "zhen is blocked while kan is active unless it is a dry-run (or li clears kan)")
		}
		if !s.SeenLi && !s.SeenDryRun && !e.DryRun {
			add("zhen-requires-li-or-dry-run", "zhen needs an earlier li or a recorded dry-run")
		}
		if s.NeedDui {
			add("stale-requires-dui", "stale ref/HEAD forces dui before zhen")
		}
	case "xun":
		if e.Blocker == "" {
			add("xun-requires-blocker", "xun needs a typed blocker (--blocker)")
		}
	case "kan":
		if e.Gap == "" {
			add("kan-requires-gap", "kan needs an explicit gap (--gap)")
		}
	case "gen":
		if e.StopReason == "" {
			add("gen-requires-stop-reason", "gen needs a stop reason (--stop-reason)")
		}
	case "dui":
		if e.TargetRef == "" {
			add("dui-requires-target-ref", "dui needs a target reference (--target-ref)")
		}
	case "li":
		if e.Provenance == "" {
			add("li-requires-provenance", "li needs provenance: exact output, diff, sha or file:line (--provenance)")
		}
	case "kun":
		// out-of-band transport only; never a semantic claim, never blocked.
	default:
		add("unknown-trigram", fmt.Sprintf("unknown trigram %q", e.Trigram))
	}
	return vs
}

// Replay checks each envelope against the state built from its predecessors.
// Every envelope is applied afterwards, so a violation does not hide later ones.
func Replay(window []Envelope) (State, []Violation) {
	var s State
	var all []Violation
	for i, e := range window {
		for _, v := range Check(s, e) {
			v.Index = i
			all = append(all, v)
		}
		s.Apply(e)
	}
	return s, all
}

// precedence is fan-in order: defensive beats forward.
var precedence = []string{"gen", "xun", "kan", "dui", "zhen", "li", "qian", "kun"}

// Fanin returns the winning trigram name among names (gen > xun > kan > dui >
// zhen > li > qian > kun). Unknown names are ignored; empty input gives "".
func Fanin(names []string) string {
	for _, p := range precedence {
		for _, n := range names {
			if strings.EqualFold(n, p) {
				return p
			}
		}
	}
	return ""
}
