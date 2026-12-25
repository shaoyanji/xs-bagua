// Command xsbagua is a client, CLI and MCP server for the xs cross.stream
// store with a Bagua epistemic envelope.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/shaoyanji/xs-bagua/app"
	"github.com/shaoyanji/xs-bagua/bagua"
	"github.com/shaoyanji/xs-bagua/mcpsrv"
	"github.com/shaoyanji/xs-bagua/xsclient"
)

var version = "0.1.0"

// Exit codes.
const (
	exitOK    = 0
	exitErr   = 1
	exitGuard = 2
)

const usage = `usage: xsbagua <command> [args]

  append ADDR TOPIC [--meta JSON] [--ttl T] --trigram NAME [bagua flags] [--guard]
         [--body TEXT | --body-file FILE|-]
  cat ADDR [--topic GLOB] [--last N] [--limit N] [--after ID] [--from ID] [--follow] [--json]
  last ADDR [TOPIC] [--n N]
  get ADDR ID
  cas-post ADDR FILE        (FILE "-" reads stdin)
  cas ADDR HASH
  validate ADDR TOPIC [--limit 50]
  delete ADDR ID --allow-delete
  serve [--addr 127.0.0.1:8110] [--xs ADDR] [--token-env XS_BAGUA_TOKEN] [--token TOKEN]
  explain | version

ADDR: ./store/sock, unix:///path, http://host:port, host:port, or "-" for $XS_ADDR.
Bagua flags: --trigram NAME --holds --evidence-tier TIER --pareto-parity=bool
  --no-ontology --no-policy --blocker S --gap S --stop-reason S --target-ref S
  --provenance S --dry-run --stale
Exit codes: 0 ok, 1 error, 2 guard violation.
`

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}

// parse parses flags allowing them before, between or after positionals.
func parse(fs *flag.FlagSet, args []string) ([]string, error) {
	var pos []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return pos, nil
		}
		pos = append(pos, args[0])
		args = args[1:]
	}
}

func newFS(name string, stderr io.Writer) *flag.FlagSet {
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	fs.SetOutput(stderr)
	return fs
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return exitErr
	}
	cmd, rest := args[0], args[1:]
	fail := func(err error) int {
		var ge *bagua.GuardError
		if errors.As(err, &ge) {
			fmt.Fprintln(stderr, "xsbagua:", err)
			return exitGuard
		}
		fmt.Fprintln(stderr, "xsbagua:", err)
		return exitErr
	}
	switch cmd {
	case "help", "-h", "--help":
		fmt.Fprint(stdout, usage)
		return exitOK
	case "version":
		fmt.Fprintln(stdout, "xs-bagua "+version)
		return exitOK
	case "explain":
		explain(stdout)
		return exitOK
	case "append":
		return fail2(cmdAppend(ctx, rest, stdin, stdout, stderr), fail)
	case "cat":
		return fail2(cmdCat(ctx, rest, stdout, stderr), fail)
	case "last":
		return fail2(cmdLast(ctx, rest, stdout, stderr), fail)
	case "get":
		return fail2(cmdGet(ctx, rest, stdout, stderr), fail)
	case "cas-post":
		return fail2(cmdCASPost(ctx, rest, stdin, stdout, stderr), fail)
	case "cas":
		return fail2(cmdCAS(ctx, rest, stdout, stderr), fail)
	case "validate":
		return cmdValidate(ctx, rest, stdout, stderr)
	case "delete":
		return fail2(cmdDelete(ctx, rest, stdout, stderr), fail)
	case "serve":
		return fail2(cmdServe(ctx, rest, stdout, stderr), fail)
	}
	fmt.Fprintf(stderr, "xsbagua: unknown command %q\n\n%s", cmd, usage)
	return exitErr
}

func fail2(err error, fail func(error) int) int {
	if err == nil {
		return exitOK
	}
	if errors.Is(err, flag.ErrHelp) {
		return exitOK
	}
	return fail(err)
}

func printJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

func need(pos []string, n int, what string) error {
	if len(pos) != n {
		return fmt.Errorf("expected %s", what)
	}
	return nil
}

func cmdAppend(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	fs := newFS("append", stderr)
	metaS := fs.String("meta", "", "extra meta as a JSON object")
	ttl := fs.String("ttl", "", "forever|ephemeral|time:<ms>|last:<n>")
	tri := fs.String("trigram", "", "trigram name (required)")
	holds := fs.Bool("holds", false, "holds (+128)")
	tier := fs.String("evidence-tier", "", "evidence tier")
	pareto := fs.Bool("pareto-parity", false, "pareto parity (+64)")
	noOnt := fs.Bool("no-ontology", false, "assert no ontology bit")
	noPol := fs.Bool("no-policy", false, "assert no policy bit")
	blocker := fs.String("blocker", "", "typed blocker (xun)")
	gap := fs.String("gap", "", "explicit gap (kan)")
	stop := fs.String("stop-reason", "", "stop reason (gen)")
	target := fs.String("target-ref", "", "target reference (dui)")
	prov := fs.String("provenance", "", "provenance (li)")
	dry := fs.Bool("dry-run", false, "record as dry-run")
	stale := fs.Bool("stale", false, "stale ref/HEAD: downgrade to kan, force dui")
	guard := fs.Bool("guard", false, "validate against the recent topic window first")
	window := fs.Int("window", app.DefaultWindow, "guard window size")
	body := fs.String("body", "", "frame body text")
	bodyFile := fs.String("body-file", "", "read body from FILE (- for stdin)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, "ADDR TOPIC"); err != nil {
		return err
	}
	if *tri == "" {
		return errors.New("--trigram is required")
	}
	meta, err := app.ParseMeta(*metaS)
	if err != nil {
		return err
	}
	data := []byte(*body)
	if *bodyFile != "" {
		if *body != "" {
			return errors.New("use only one of --body and --body-file")
		}
		if data, err = readFile(*bodyFile, stdin); err != nil {
			return err
		}
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	res, err := app.Append(ctx, c, app.AppendRequest{
		Topic: pos[1], Body: data, Meta: meta, TTL: *ttl, Guard: *guard, Window: *window,
		Bagua: bagua.Spec{Trigram: *tri, Holds: *holds, EvidenceTier: *tier, ParetoParity: *pareto,
			NoOntology: *noOnt, NoPolicy: *noPol, Blocker: *blocker, Gap: *gap, StopReason: *stop,
			TargetRef: *target, Provenance: *prov, DryRun: *dry, Stale: *stale},
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(stdout, "%s %s %s byte=%d\n", res.Frame.ID, res.Frame.Topic, res.Tag, res.Bagua.Byte)
	return nil
}

func readFile(path string, stdin io.Reader) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(stdin)
	}
	return os.ReadFile(path)
}

func cmdCat(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFS("cat", stderr)
	topic := fs.String("topic", "", "topic glob")
	last := fs.Int("last", 0, "newest N")
	limit := fs.Int("limit", 0, "max frames")
	after := fs.String("after", "", "after id")
	from := fs.String("from", "", "from id")
	follow := fs.Bool("follow", false, "follow new frames")
	asJSON := fs.Bool("json", false, "print annotated frames as JSON lines")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 1, "ADDR"); err != nil {
		return err
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	err = c.Cat(ctx, xsclient.CatOptions{Topic: *topic, Last: *last, Limit: *limit, After: *after, From: *from, Follow: *follow}, func(f xsclient.Frame) error {
		a := app.Annotate(f)
		if *asJSON {
			return enc.Encode(a)
		}
		line := fmt.Sprintf("%s %s %s", a.ID, a.Topic, a.Tag)
		if a.Advisory != "" {
			line += " advisory: " + a.Advisory
		}
		_, err := fmt.Fprintln(stdout, line)
		return err
	})
	if err != nil && ctx.Err() != nil && *follow {
		return nil // interrupted follow is a normal end
	}
	return err
}

func cmdLast(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFS("last", stderr)
	n := fs.Int("n", 1, "number of frames")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) < 1 || len(pos) > 2 {
		return errors.New("expected ADDR [TOPIC]")
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	topic := ""
	if len(pos) == 2 {
		topic = pos[1]
	}
	fr, err := c.Last(ctx, topic, *n)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(stdout)
	for _, a := range app.AnnotateAll(fr) {
		if err := enc.Encode(a); err != nil {
			return err
		}
	}
	return nil
}

func cmdGet(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	pos, err := parse(newFS("get", stderr), args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, "ADDR ID"); err != nil {
		return err
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	f, err := c.Get(ctx, pos[1])
	if err != nil {
		return err
	}
	return printJSON(stdout, app.Annotate(f))
}

func cmdCASPost(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) error {
	pos, err := parse(newFS("cas-post", stderr), args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, "ADDR FILE"); err != nil {
		return err
	}
	data, err := readFile(pos[1], stdin)
	if err != nil {
		return err
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	h, err := c.CASPost(ctx, data)
	if err != nil {
		return err
	}
	fmt.Fprintln(stdout, h)
	return nil
}

func cmdCAS(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	pos, err := parse(newFS("cas", stderr), args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, "ADDR HASH"); err != nil {
		return err
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	b, err := c.CASGet(ctx, pos[1])
	if err != nil {
		return err
	}
	_, err = stdout.Write(b)
	return err
}

func cmdValidate(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	fs := newFS("validate", stderr)
	limit := fs.Int("limit", app.DefaultWindow, "frames to replay")
	pos, err := parse(fs, args)
	if err == nil {
		err = need(pos, 2, "ADDR TOPIC")
	}
	var c *xsclient.Client
	if err == nil {
		c, err = xsclient.New(pos[0])
	}
	var rep app.Report
	if err == nil {
		rep, err = app.Validate(ctx, c, pos[1], *limit)
	}
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		fmt.Fprintln(stderr, "xsbagua:", err)
		return exitErr
	}
	fmt.Fprintf(stdout, "topic=%s frames=%d checked=%d ungrounded=%d violations=%d\n", rep.Topic, rep.Frames, rep.Checked, rep.Ungrounded, len(rep.Violations))
	for _, v := range rep.Violations {
		fmt.Fprintf(stdout, "  frame %s: %s\n", v.ID, v)
	}
	if !rep.OK {
		fmt.Fprintln(stderr, "xsbagua: guard violation:", rep.Violations[0].Rule)
		return exitGuard
	}
	return exitOK
}

func cmdDelete(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFS("delete", stderr)
	allow := fs.Bool("allow-delete", false, "permit DELETE /{id}")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if err := need(pos, 2, "ADDR ID"); err != nil {
		return err
	}
	c, err := xsclient.New(pos[0])
	if err != nil {
		return err
	}
	c.AllowDelete = *allow
	if err := c.Delete(ctx, pos[1]); err != nil {
		return err
	}
	fmt.Fprintln(stdout, "deleted", pos[1])
	return nil
}

func cmdServe(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	fs := newFS("serve", stderr)
	addr := fs.String("addr", "127.0.0.1:8110", "listen address")
	xs := fs.String("xs", "", "xs store address (default $XS_ADDR)")
	tokenEnv := fs.String("token-env", "XS_BAGUA_TOKEN", "env var holding the auth token")
	token := fs.String("token", "", "auth token (prefer --token-env)")
	pos, err := parse(fs, args)
	if err != nil {
		return err
	}
	if len(pos) != 0 {
		return errors.New("serve takes no positional arguments")
	}
	tok := *token
	if tok == "" && *tokenEnv != "" {
		tok = os.Getenv(*tokenEnv)
	}
	c, err := xsclient.New(*xs)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *addr)
	if err != nil {
		return err
	}
	if tok == "" {
		if h, _, _ := net.SplitHostPort(*addr); h != "127.0.0.1" && h != "localhost" && h != "::1" {
			fmt.Fprintln(stderr, "xsbagua: warning: no token set and listening on a non-loopback address")
		}
	}
	srv := &http.Server{Handler: (&mcpsrv.Server{Client: c, Token: tok, Version: version}).Handler(), ReadHeaderTimeout: 10 * time.Second}
	fmt.Fprintf(stdout, "xsbagua serving MCP on %s (auth %s)\n", ln.Addr(), map[bool]string{true: "on", false: "off"}[tok != ""])
	errc := make(chan error, 1)
	go func() { errc <- srv.Serve(ln) }()
	select {
	case <-ctx.Done():
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		return srv.Shutdown(sctx)
	case err := <-errc:
		return err
	}
}

func explain(w io.Writer) {
	fmt.Fprintln(w, "Bagua tag: [bagua:<trigram>:<bits>:<code>:<meaning>:<act>]")
	fmt.Fprintln(w, "code = bit0 epistemics + bit1 ontology + bit2 policy")
	fmt.Fprintln(w, "oracle byte = code + evidence_rank*8 + (pareto_parity ? 64 : 0) + (holds ? 128 : 0)")
	fmt.Fprintln(w)
	for _, t := range bagua.Trigrams {
		fmt.Fprintf(w, "%s %-5s %s %d %-18s %s\n", t.Glyph, t.Name, t.Bits, t.Code, t.Meaning, t.Act)
	}
	fmt.Fprintln(w, "\nEvidence tiers (rank): eval=0 test=1 source=2 doc=3 heuristic=4 hearsay=5 prose=6 none=7 (default)")
	fmt.Fprintln(w, "\nGuards (exit 2 on violation):")
	for _, l := range strings.Split(strings.TrimSpace(`
qian needs an earlier li or dui, and no active kan or xun
xun needs --blocker; it stays active until li+provenance or gen
kan needs --gap; it blocks qian and zhen until li+provenance or gen
zhen needs an earlier li or a dry-run, and is blocked by active kan unless --dry-run
gen needs --stop-reason
dui needs --target-ref
li needs --provenance
kun is out-of-band only and never blocked
--stale downgrades the posture to kan and forces dui before qian or zhen
fan-in precedence: gen > xun > kan > dui > zhen > li > qian > kun`), "\n") {
		fmt.Fprintln(w, "  "+l)
	}
}
