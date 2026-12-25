// Package fakexs is an in-memory fake of the xs store HTTP API for tests.
package fakexs

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// Req records one request seen by the fake.
type Req struct {
	Method, Path, Query string
	Header              http.Header
	Body                []byte
}

type frame struct {
	ID    string          `json:"id"`
	Topic string          `json:"topic"`
	Hash  string          `json:"hash,omitempty"`
	Meta  json.RawMessage `json:"meta,omitempty"`
	TTL   json.RawMessage `json:"ttl,omitempty"`
}

// Server is the fake store. Use Handler with httptest.
type Server struct {
	mu     sync.Mutex
	frames []frame
	cas    map[string][]byte
	reqs   []Req
	n      int
}

func New() *Server { return &Server{cas: map[string][]byte{}} }

// Requests returns a copy of the recorded requests.
func (s *Server) Requests() []Req {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Req(nil), s.reqs...)
}

// Last returns the most recent recorded request.
func (s *Server) LastReq() Req {
	r := s.Requests()
	return r[len(r)-1]
}

// FrameCount returns the number of stored frames.
func (s *Server) FrameCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.frames)
}

func match(glob, topic string) bool {
	if glob == "" {
		return true
	}
	for _, g := range strings.Split(glob, ",") {
		g = strings.TrimSpace(g)
		switch {
		case g == "*" || g == topic:
			return true
		case strings.HasSuffix(g, ".*") && strings.HasPrefix(topic, strings.TrimSuffix(g, "*")):
			return true
		}
	}
	return false
}

func (s *Server) add(topic string, meta json.RawMessage, ttl, hash string) frame {
	s.n++
	f := frame{ID: fmt.Sprintf("%025d", s.n), Topic: topic, Hash: hash, Meta: meta}
	if ttl != "" {
		f.TTL, _ = json.Marshal(ttl)
	}
	s.frames = append(s.frames, f)
	return f
}

func (s *Server) filter(topic string) []frame {
	var out []frame
	for _, f := range s.frames {
		if match(topic, f.Topic) {
			out = append(out, f)
		}
	}
	return out
}

func (s *Server) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		s.mu.Lock()
		defer s.mu.Unlock()
		s.reqs = append(s.reqs, Req{r.Method, r.URL.Path, r.URL.RawQuery, r.Header.Clone(), body})
		q := r.URL.Query()
		p := r.URL.Path
		writeJSON := func(v any) { w.Header().Set("Content-Type", "application/json"); _ = json.NewEncoder(w).Encode(v) }
		switch {
		case r.Method == "GET" && p == "/":
			fs := s.filter(q.Get("topic"))
			if a := q.Get("after"); a != "" {
				fs = pick(fs, func(f frame) bool { return f.ID > a })
			}
			if a := q.Get("from"); a != "" {
				fs = pick(fs, func(f frame) bool { return f.ID >= a })
			}
			if n, _ := strconv.Atoi(q.Get("last")); n > 0 && len(fs) > n {
				fs = fs[len(fs)-n:]
			}
			if n, _ := strconv.Atoi(q.Get("limit")); n > 0 && len(fs) > n {
				fs = fs[:n]
			}
			sse := strings.Contains(r.Header.Get("Accept"), "text/event-stream")
			if sse {
				w.Header().Set("Content-Type", "text/event-stream")
			}
			for _, f := range fs {
				b, _ := json.Marshal(f)
				if sse {
					fmt.Fprintf(w, "id: %s\ndata: %s\n\n", f.ID, b)
				} else {
					fmt.Fprintf(w, "%s\n", b)
				}
			}
		case r.Method == "GET" && p == "/version":
			fmt.Fprint(w, "0.0.0-fake\n")
		case r.Method == "GET" && (p == "/last" || strings.HasPrefix(p, "/last/")):
			fs := s.filter(strings.TrimPrefix(strings.TrimPrefix(p, "/last"), "/"))
			if len(fs) == 0 {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			n, _ := strconv.Atoi(q.Get("last"))
			if n <= 0 {
				writeJSON(fs[len(fs)-1])
				return
			}
			if len(fs) > n {
				fs = fs[len(fs)-n:]
			}
			// newest first, to exercise client-side ordering
			sort.Slice(fs, func(i, j int) bool { return fs[i].ID > fs[j].ID })
			for _, f := range fs {
				b, _ := json.Marshal(f)
				fmt.Fprintf(w, "%s\n", b)
			}
		case r.Method == "POST" && strings.HasPrefix(p, "/append/"):
			var meta json.RawMessage
			if h := r.Header.Get("xs-meta"); h != "" {
				b, err := base64.StdEncoding.DecodeString(h)
				if err != nil || !json.Valid(b) {
					http.Error(w, "bad xs-meta", 400)
					return
				}
				meta = b
			}
			sum := sha256.Sum256(body)
			hash := "sha256-" + hex.EncodeToString(sum[:])
			s.cas[hash] = body
			writeJSON(s.add(strings.TrimPrefix(p, "/append/"), meta, q.Get("ttl"), hash))
		case r.Method == "POST" && p == "/append-batch":
			var added []frame
			sc := bufio.NewScanner(strings.NewReader(string(body)))
			sc.Buffer(make([]byte, 1<<20), 1<<20)
			for sc.Scan() {
				if strings.TrimSpace(sc.Text()) == "" {
					continue
				}
				var in struct {
					Topic string          `json:"topic"`
					Meta  json.RawMessage `json:"meta"`
					TTL   string          `json:"ttl"`
					Hash  string          `json:"hash"`
				}
				if json.Unmarshal(sc.Bytes(), &in) != nil || in.Topic == "" {
					http.Error(w, "bad line", 400)
					return
				}
				added = append(added, s.add(in.Topic, in.Meta, in.TTL, in.Hash))
			}
			for _, f := range added {
				b, _ := json.Marshal(f)
				fmt.Fprintf(w, "%s\n", b)
			}
		case r.Method == "POST" && p == "/cas":
			sum := sha256.Sum256(body)
			hash := "sha256-" + hex.EncodeToString(sum[:])
			s.cas[hash] = body
			fmt.Fprint(w, hash)
		case r.Method == "GET" && strings.HasPrefix(p, "/cas/"):
			b, ok := s.cas[strings.TrimPrefix(p, "/cas/")]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Write(b)
		case r.Method == "GET" && len(p) > 1:
			id := p[1:]
			for _, f := range s.frames {
				if f.ID == id {
					writeJSON(f)
					return
				}
			}
			http.NotFound(w, r)
		case r.Method == "DELETE" && len(p) > 1:
			id := p[1:]
			for i, f := range s.frames {
				if f.ID == id {
					s.frames = append(s.frames[:i], s.frames[i+1:]...)
					w.WriteHeader(http.StatusNoContent)
					return
				}
			}
			http.NotFound(w, r)
		default:
			http.NotFound(w, r)
		}
	})
}

func pick(fs []frame, keep func(frame) bool) []frame {
	var out []frame
	for _, f := range fs {
		if keep(f) {
			out = append(out, f)
		}
	}
	return out
}
