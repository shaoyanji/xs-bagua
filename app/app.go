// Package app holds the logic shared by the CLI and the MCP server:
// bagua-wrapped appends, annotated reads and window validation.
package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/shaoyanji/xs-bagua/bagua"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

// DefaultWindow is the number of recent frames consulted by guards.
const DefaultWindow = 50

// AppendRequest describes one bagua-wrapped append.
type AppendRequest struct {
	Topic  string
	Body   []byte
	Meta   map[string]any
	TTL    string
	Bagua  bagua.Spec
	Guard  bool
	Window int
}

// AppendResult is the stored frame plus the envelope that was written.
type AppendResult struct {
	Frame xsclient.Frame `json:"frame"`
	Bagua bagua.Envelope `json:"bagua"`
	Tag   string         `json:"tag"`
}

// BuildMeta merges user meta with the envelope: meta.bagua and meta.tag.
// User meta may not set those two keys itself.
func BuildMeta(user map[string]any, env bagua.Envelope) (map[string]any, error) {
	out := make(map[string]any, len(user)+2)
	for k, v := range user {
		if k == "bagua" || k == "tag" {
			return nil, fmt.Errorf("meta key %q is reserved for the bagua envelope", k)
		}
		out[k] = v
	}
	out["bagua"] = env
	out["tag"] = env.Tag()
	return out, nil
}

// Envelopes extracts the grounded envelopes from frames (oldest first) and
// counts frames without a valid envelope.
func Envelopes(frames []xsclient.Frame) (envs []bagua.Envelope, ids []string, ungrounded int) {
	for _, f := range frames {
		e, adv := bagua.Extract(f.Meta)
		if adv != "" {
			ungrounded++
			continue
		}
		envs = append(envs, e)
		ids = append(ids, f.ID)
	}
	return
}

// Append builds the envelope, optionally guard-checks it against the recent
// topic window, then appends. A guard failure returns *bagua.GuardError and
// writes nothing.
func Append(ctx context.Context, c *xsclient.Client, req AppendRequest) (AppendResult, error) {
	if err := xsclient.ValidTopic(req.Topic); err != nil {
		return AppendResult{}, err
	}
	env, err := bagua.Build(req.Bagua)
	if err != nil {
		return AppendResult{}, err
	}
	meta, err := BuildMeta(req.Meta, env)
	if err != nil {
		return AppendResult{}, err
	}
	if req.Guard {
		w := req.Window
		if w <= 0 {
			w = DefaultWindow
		}
		frames, err := c.Last(ctx, req.Topic, w)
		if err != nil {
			return AppendResult{}, fmt.Errorf("guard window: %w", err)
		}
		envs, _, _ := Envelopes(frames)
		var st bagua.State
		for _, e := range envs {
			st.Apply(e)
		}
		if vs := bagua.Check(st, env); len(vs) > 0 {
			return AppendResult{}, &bagua.GuardError{Violations: vs}
		}
	}
	f, err := c.Append(ctx, req.Topic, req.Body, meta, req.TTL)
	if err != nil {
		return AppendResult{}, err
	}
	return AppendResult{Frame: f, Bagua: env, Tag: env.Tag()}, nil
}

// Annotated is a frame plus its envelope. Frames without one carry the kun
// envelope and an advisory; they are never dropped.
type Annotated struct {
	xsclient.Frame
	Bagua    bagua.Envelope `json:"bagua"`
	Tag      string         `json:"tag"`
	Advisory string         `json:"advisory,omitempty"`
}

// Annotate extracts the envelope from a frame.
func Annotate(f xsclient.Frame) Annotated {
	e, adv := bagua.Extract(f.Meta)
	return Annotated{Frame: f, Bagua: e, Tag: e.Tag(), Advisory: adv}
}

// AnnotateAll annotates every frame in order.
func AnnotateAll(fs []xsclient.Frame) []Annotated {
	out := make([]Annotated, len(fs))
	for i, f := range fs {
		out[i] = Annotate(f)
	}
	return out
}

// Report is the result of validating a topic window.
type Report struct {
	Topic      string            `json:"topic"`
	Frames     int               `json:"frames"`
	Checked    int               `json:"checked"`
	Ungrounded int               `json:"ungrounded"`
	Violations []bagua.Violation `json:"violations"`
	OK         bool              `json:"ok"`
}

// Validate replays the last limit frames of topic through the guards.
func Validate(ctx context.Context, c *xsclient.Client, topic string, limit int) (Report, error) {
	if topic == "" {
		return Report{}, errors.New("topic is required")
	}
	if limit <= 0 {
		limit = DefaultWindow
	}
	frames, err := c.Last(ctx, topic, limit)
	if err != nil {
		return Report{}, err
	}
	envs, ids, ung := Envelopes(frames)
	_, vs := bagua.Replay(envs)
	for i := range vs {
		vs[i].ID = ids[vs[i].Index]
	}
	if vs == nil {
		vs = []bagua.Violation{}
	}
	return Report{Topic: topic, Frames: len(frames), Checked: len(envs), Ungrounded: ung, Violations: vs, OK: len(vs) == 0}, nil
}

// ParseMeta decodes a --meta JSON object ("" gives nil).
func ParseMeta(s string) (map[string]any, error) {
	if s == "" {
		return nil, nil
	}
	var m map[string]any
	if err := json.Unmarshal([]byte(s), &m); err != nil || m == nil {
		return nil, errors.New("meta must be a JSON object")
	}
	return m, nil
}
