package xsclient

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// MaxBatch is the largest number of frames accepted by /append-batch.
const MaxBatch = 1024

// MaxBody caps how much of a response body is read into memory.
const MaxBody = 64 << 20

var (
	ErrNotFound      = errors.New("not found")
	ErrDeleteRefused = errors.New("delete refused: append-only client (pass --allow-delete)")
)

// StatusError is returned for non-2xx responses.
type StatusError struct {
	Code int
	Body string
}

func (e *StatusError) Error() string {
	return fmt.Sprintf("xs: HTTP %d: %s", e.Code, strings.TrimSpace(e.Body))
}

func (e *StatusError) Is(target error) bool { return target == ErrNotFound && e.Code == 404 }

// Frame is an xs frame as returned by the store.
type Frame struct {
	ID    string          `json:"id"`
	Topic string          `json:"topic"`
	Hash  string          `json:"hash,omitempty"`
	Meta  json.RawMessage `json:"meta,omitempty"`
	TTL   json.RawMessage `json:"ttl,omitempty"`
	Raw   json.RawMessage `json:"-"`
}

// Client talks to one xs store. Delete is refused unless AllowDelete is set.
type Client struct {
	HTTP        *http.Client
	Base        string
	AllowDelete bool
}

// New builds a client for addr (see ParseAddr).
func New(addr string) (*Client, error) {
	t, err := ParseAddr(addr)
	if err != nil {
		return nil, err
	}
	return FromTarget(t), nil
}

// FromTarget builds a client for a parsed target.
func FromTarget(t Target) *Client {
	tr := &http.Transport{DisableCompression: true}
	if t.Unix != "" {
		path := t.Unix
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}
	}
	return &Client{HTTP: &http.Client{Transport: tr}, Base: t.Base}
}

func (c *Client) do(ctx context.Context, method, path string, q url.Values, body io.Reader, hdr map[string]string) (*http.Response, error) {
	u := c.Base + path
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, u, body)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode/100 != 2 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		resp.Body.Close()
		return nil, &StatusError{Code: resp.StatusCode, Body: string(b)}
	}
	return resp, nil
}

func readAll(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxBody+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxBody {
		return nil, fmt.Errorf("response larger than %d bytes", MaxBody)
	}
	return b, nil
}

func decodeFrame(raw []byte) (Frame, error) {
	var f Frame
	if err := json.Unmarshal(raw, &f); err != nil {
		return Frame{}, fmt.Errorf("decode frame: %w", err)
	}
	f.Raw = append(json.RawMessage(nil), raw...)
	return f, nil
}

func decodeFrames(r io.Reader) ([]Frame, error) {
	dec := json.NewDecoder(r)
	var out []Frame
	for {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			return out, nil
		} else if err != nil {
			return nil, fmt.Errorf("decode frames: %w", err)
		}
		f, err := decodeFrame(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
}

// CatOptions are the query parameters of GET /.
type CatOptions struct {
	Follow        bool
	FollowMS      int // heartbeat in ms; implies follow
	New           bool
	After         string
	From          string
	Limit         int
	Last          int
	Topic         string
	WithTimestamp bool
	SSE           bool // Accept: text/event-stream
}

// Query renders the options as URL query values.
func (o CatOptions) Query() url.Values {
	q := url.Values{}
	if o.FollowMS > 0 {
		q.Set("follow", strconv.Itoa(o.FollowMS))
	} else if o.Follow {
		q.Set("follow", "true")
	}
	if o.New {
		q.Set("new", "true")
	}
	if o.After != "" {
		q.Set("after", o.After)
	}
	if o.From != "" {
		q.Set("from", o.From)
	}
	if o.Limit > 0 {
		q.Set("limit", strconv.Itoa(o.Limit))
	}
	if o.Last > 0 {
		q.Set("last", strconv.Itoa(o.Last))
	}
	if o.Topic != "" {
		q.Set("topic", o.Topic)
	}
	if o.WithTimestamp {
		q.Set("with-timestamp", "true")
	}
	return q
}

// Cat streams frames to fn until the stream ends, fn returns an error, or ctx
// is cancelled. NDJSON by default, SSE when o.SSE.
func (c *Client) Cat(ctx context.Context, o CatOptions, fn func(Frame) error) error {
	hdr := map[string]string{}
	if o.SSE {
		hdr["Accept"] = "text/event-stream"
	}
	resp, err := c.do(ctx, "GET", "/", o.Query(), nil, hdr)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	br := bufio.NewReaderSize(resp.Body, 64*1024)
	var data bytes.Buffer
	emit := func(b []byte) error {
		b = bytes.TrimSpace(b)
		if len(b) == 0 {
			return nil
		}
		f, err := decodeFrame(b)
		if err != nil {
			return err
		}
		return fn(f)
	}
	for {
		line, rerr := br.ReadBytes('\n')
		if len(line) > 0 {
			if o.SSE {
				l := strings.TrimRight(string(line), "\r\n")
				switch {
				case l == "":
					if err := emit(data.Bytes()); err != nil {
						return err
					}
					data.Reset()
				case strings.HasPrefix(l, "data:"):
					data.WriteString(strings.TrimPrefix(strings.TrimPrefix(l, "data:"), " "))
				}
			} else if err := emit(line); err != nil {
				return err
			}
		}
		if rerr != nil {
			if rerr == io.EOF {
				if o.SSE {
					return emit(data.Bytes())
				}
				return nil
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return rerr
		}
	}
}

// CatAll collects frames from a non-follow cat.
func (c *Client) CatAll(ctx context.Context, o CatOptions) ([]Frame, error) {
	var out []Frame
	err := c.Cat(ctx, o, func(f Frame) error { out = append(out, f); return nil })
	return out, err
}

// Append posts a frame: POST /append/{topic}?ttl= with base64 xs-meta.
// Runtime-owned topics (xs.*) are refused.
func (c *Client) Append(ctx context.Context, topic string, body []byte, meta map[string]any, ttl string) (Frame, error) {
	if err := ValidTopic(topic); err != nil {
		return Frame{}, err
	}
	if RuntimeOwned(topic) {
		return Frame{}, fmt.Errorf("topic %q is runtime-owned (xs.*) and read-only", topic)
	}
	if err := ValidTTL(ttl); err != nil {
		return Frame{}, err
	}
	hdr := map[string]string{"Content-Type": "application/octet-stream"}
	if meta != nil {
		mb, err := json.Marshal(meta)
		if err != nil {
			return Frame{}, err
		}
		hdr["xs-meta"] = base64.StdEncoding.EncodeToString(mb)
	}
	q := url.Values{}
	if ttl != "" {
		q.Set("ttl", ttl)
	}
	resp, err := c.do(ctx, "POST", "/append/"+topic, q, bytes.NewReader(body), hdr)
	if err != nil {
		return Frame{}, err
	}
	defer resp.Body.Close()
	b, err := readAll(resp.Body)
	if err != nil {
		return Frame{}, err
	}
	return decodeFrame(b)
}

// BatchFrame is one line of POST /append-batch.
type BatchFrame struct {
	Topic string         `json:"topic"`
	Meta  map[string]any `json:"meta,omitempty"`
	TTL   string         `json:"ttl,omitempty"`
	Hash  string         `json:"hash,omitempty"`
}

// AppendBatch posts up to MaxBatch frames, all-or-nothing on the server.
func (c *Client) AppendBatch(ctx context.Context, frames []BatchFrame) ([]Frame, error) {
	if len(frames) == 0 {
		return nil, errors.New("empty batch")
	}
	if len(frames) > MaxBatch {
		return nil, fmt.Errorf("batch of %d exceeds %d frames", len(frames), MaxBatch)
	}
	var buf bytes.Buffer
	for i, f := range frames {
		if err := ValidTopic(f.Topic); err != nil {
			return nil, fmt.Errorf("frame %d: %w", i, err)
		}
		if RuntimeOwned(f.Topic) {
			return nil, fmt.Errorf("frame %d: topic %q is runtime-owned", i, f.Topic)
		}
		if err := ValidTTL(f.TTL); err != nil {
			return nil, fmt.Errorf("frame %d: %w", i, err)
		}
		b, err := json.Marshal(f)
		if err != nil {
			return nil, err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	resp, err := c.do(ctx, "POST", "/append-batch", nil, &buf, map[string]string{"Content-Type": "application/x-ndjson"})
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return decodeFrames(io.LimitReader(resp.Body, MaxBody))
}

// Get fetches one frame: GET /{id}. A missing frame yields ErrNotFound.
func (c *Client) Get(ctx context.Context, id string) (Frame, error) {
	if err := ValidID(id); err != nil {
		return Frame{}, err
	}
	resp, err := c.do(ctx, "GET", "/"+id, nil, nil, nil)
	if err != nil {
		return Frame{}, err
	}
	defer resp.Body.Close()
	b, err := readAll(resp.Body)
	if err != nil {
		return Frame{}, err
	}
	return decodeFrame(b)
}

// Last fetches the newest frame(s): GET /last[/{topic}]?last=N. The result is
// sorted oldest to newest. topic may be empty (all topics). An empty store
// (204) yields no frames.
func (c *Client) Last(ctx context.Context, topic string, n int) ([]Frame, error) {
	path := "/last"
	if topic != "" {
		if err := ValidTopic(topic); err != nil {
			return nil, err
		}
		path += "/" + topic
	}
	q := url.Values{}
	if n > 0 {
		q.Set("last", strconv.Itoa(n))
	}
	resp, err := c.do(ctx, "GET", path, q, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	fs, err := decodeFrames(io.LimitReader(resp.Body, MaxBody))
	if err != nil {
		return nil, err
	}
	sort.SliceStable(fs, func(i, j int) bool { return fs[i].ID < fs[j].ID })
	return fs, nil
}

// CASPost stores content and returns its hash.
func (c *Client) CASPost(ctx context.Context, data []byte) (string, error) {
	resp, err := c.do(ctx, "POST", "/cas", nil, bytes.NewReader(data), map[string]string{"Content-Type": "application/octet-stream"})
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := readAll(resp.Body)
	if err != nil {
		return "", err
	}
	h := strings.TrimSpace(string(b))
	var s string
	if json.Unmarshal([]byte(h), &s) == nil {
		h = s
	}
	if h == "" {
		return "", errors.New("xs returned an empty hash")
	}
	return h, nil
}

// CASGet fetches raw content by hash.
func (c *Client) CASGet(ctx context.Context, hash string) ([]byte, error) {
	if hash == "" || strings.ContainsAny(hash, "/?#\\ ") {
		return nil, fmt.Errorf("invalid hash %q", hash)
	}
	resp, err := c.do(ctx, "GET", "/cas/"+url.PathEscape(hash), nil, nil, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return readAll(resp.Body)
}

// Version returns the body of GET /version.
func (c *Client) Version(ctx context.Context) (string, error) {
	resp, err := c.do(ctx, "GET", "/version", nil, nil, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	b, err := readAll(resp.Body)
	return strings.TrimSpace(string(b)), err
}

// Delete removes a frame. It never sends a request unless AllowDelete is set.
func (c *Client) Delete(ctx context.Context, id string) error {
	if !c.AllowDelete {
		return ErrDeleteRefused
	}
	if err := ValidID(id); err != nil {
		return err
	}
	resp, err := c.do(ctx, "DELETE", "/"+id, nil, nil, nil)
	if err != nil {
		return err
	}
	return resp.Body.Close()
}
