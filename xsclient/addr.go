// Package xsclient is a client for the cross.stream (xs) store HTTP API.
package xsclient

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"
)

// Target is a parsed store address.
type Target struct {
	Unix string // unix socket path, when non-empty
	Base string // base URL used for requests
}

// ParseAddr accepts a socket path (./store/sock), unix:///path,
// http(s)://host:port or host:port. An empty address falls back to $XS_ADDR.
func ParseAddr(addr string) (Target, error) {
	addr = strings.TrimSpace(addr)
	if addr == "" || addr == "-" {
		addr = strings.TrimSpace(os.Getenv("XS_ADDR"))
	}
	switch {
	case addr == "":
		return Target{}, errors.New("no store address (pass ADDR or set XS_ADDR)")
	case strings.HasPrefix(addr, "unix://"):
		p := strings.TrimPrefix(addr, "unix://")
		if p == "" {
			return Target{}, errors.New("empty unix socket path")
		}
		return Target{Unix: p, Base: "http://xs"}, nil
	case strings.HasPrefix(addr, "http://"), strings.HasPrefix(addr, "https://"):
		return Target{Base: strings.TrimRight(addr, "/")}, nil
	case strings.Contains(addr, "/"), strings.HasSuffix(addr, ".sock"):
		return Target{Unix: addr, Base: "http://xs"}, nil
	case strings.Contains(addr, ":"):
		return Target{Base: "http://" + addr}, nil
	}
	return Target{}, fmt.Errorf("cannot interpret address %q", addr)
}

var topicRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_.-]*$`)

// ValidTopic enforces the xs topic grammar: [A-Za-z_][A-Za-z0-9_.-]*, at most
// 255 bytes, no "..", no trailing dot.
func ValidTopic(t string) error {
	switch {
	case t == "":
		return errors.New("topic is empty")
	case len(t) > 255:
		return errors.New("topic longer than 255 bytes")
	case !topicRe.MatchString(t):
		return fmt.Errorf("topic %q does not match [A-Za-z_][A-Za-z0-9_.-]*", t)
	case strings.Contains(t, ".."):
		return fmt.Errorf("topic %q contains ..", t)
	case strings.HasSuffix(t, "."):
		return fmt.Errorf("topic %q has a trailing dot", t)
	}
	return nil
}

// RuntimeOwned reports whether the topic belongs to the xs runtime (xs.*).
func RuntimeOwned(t string) bool { return t == "xs" || strings.HasPrefix(t, "xs.") }

var ttlRe = regexp.MustCompile(`^(forever|ephemeral|time:[0-9]+|last:[0-9]+)$`)

// ValidTTL checks forever|ephemeral|time:<ms>|last:<n>. Empty is allowed.
func ValidTTL(ttl string) error {
	if ttl == "" || ttlRe.MatchString(ttl) {
		return nil
	}
	return fmt.Errorf("invalid ttl %q (want forever|ephemeral|time:<ms>|last:<n>)", ttl)
}

var idRe = regexp.MustCompile(`^[0-9A-Za-z]{1,64}$`)

// ValidID checks that a frame id is a plain alphanumeric SCRU128-style token.
func ValidID(id string) error {
	if !idRe.MatchString(id) {
		return fmt.Errorf("invalid frame id %q", id)
	}
	return nil
}
