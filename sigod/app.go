package main

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/danielgtaylor/huma/v2"

	"github.com/opengovpt/sigo/sigod/internal/web"
)

//go:embed page/index.html page/app.css page/app.js
var pageFiles embed.FS

// app is sigod on a person's own computer: the API on the loopback address, and a page in that person's
// browser, where they sign in to SIGO, read each prepared import and confirm it. sigod makes both tokens for
// the run. The approver's goes only to a page where somebody typed the SIGO account: whoever knows that
// account can change SIGO without sigod, so the token gives them nothing more. AIs on the same computer reach
// the API through sigod mcp, which finds the reader's token in a note sigod leaves.
type app struct {
	s       *service
	base    string // SIGO's address
	log     *slog.Logger
	quit    context.CancelFunc
	ending  <-chan struct{} // closed once sigod is asked to end
	trying  chan struct{}   // the turn to ask SIGO about an account: one at a time
	signing sync.Mutex      // one change of session at a time
}

// appAddr is where sigod app listens unless told otherwise.
var appAddr = "127.0.0.1:8080"

// realSIGO is SIGO's address.
const realSIGO = "https://www.sigo.pt"

// runApp runs sigod app until ctx ends; the person reads the page's address on out.
func runApp(ctx context.Context, log *slog.Logger, args []string, out io.Writer) error {
	fs := flag.NewFlagSet("app", flag.ExitOnError)
	addr := fs.String("addr", appAddr, "where to listen, on this computer only; when not given and that port is taken, a free one")
	base := fs.String("sigo", realSIGO, "SIGO's address")
	noBrowser := fs.Bool("no-browser", false, "do not open the page: print its address only")
	fs.Parse(args)
	if host, _, err := net.SplitHostPort(*addr); err != nil || !loopback(host) {
		return errors.New("sigod app listens only on this computer, such as 127.0.0.1:8080; to serve a network, use sigod serve behind TLS")
	}
	if _, err := web.Secure(*base); err != nil {
		return fmt.Errorf("SIGO's address: %w", err)
	}
	// sigod app reads no account and no token, and the browser it starts inherits none.
	for _, name := range []string{"SIGO_USER", "SIGO_PASSWORD", "SIGOD_TOKEN", "SIGOD_APPROVER_TOKEN"} {
		os.Unsetenv(name)
	}
	show := func(said, page string) {
		if *noBrowser {
			fmt.Fprintf(out, "\nsigod: %s em %s, só neste computador. Abra esse endereço no seu navegador.\n", said, page)
			return
		}
		fmt.Fprintf(out, "\nsigod: %s em %s, só neste computador. A página abre no seu navegador; se não abrir, abra esse endereço.\n", said, page)
		if err := openBrowser(page); err != nil {
			log.Warn("could not open the browser", "err", err.Error())
		}
	}
	// One sigod app for each user of this computer: started again, it shows the first one's page and ends. A run
	// that was killed leaves its note, so the first one must prove it is there (running).
	if n, err := readNote(); err == nil {
		if page, ok := running(ctx, n); ok {
			show("já estava aberto", page)
			return nil
		}
	}
	ctx, quit := context.WithCancel(ctx)
	defer quit()
	s, h := newService(nil, secret(), secret(), log)
	a := &app{s: s, base: *base, log: log, quit: quit, ending: ctx.Done()}
	a.routes()
	ln, err := net.Listen("tcp", *addr)
	given := false
	fs.Visit(func(f *flag.Flag) { given = given || f.Name == "addr" })
	if err != nil && !given {
		// The usual port is taken: any free one does, as the note and what sigod prints carry it.
		ln, err = net.Listen("tcp", "127.0.0.1:0")
	}
	if err != nil {
		return err
	}
	at := ln.Addr().String()
	if err := writeNote(note{URL: "http://" + at + "/mcp", Token: s.reader}); err != nil {
		log.Warn("AIs on this computer will not find sigod", "err", err.Error())
	}
	defer removeNote(s.reader)
	show("está aberto", "http://"+at+"/")
	fmt.Fprint(out, "Para terminar, feche esta janela ou escolha «Terminar o sigod» na página.\n\n")
	return serveOn(ctx, log, ln, a.local(h), func() {
		if c, _ := s.endSession(); c != nil {
			c.SignOut(context.Background())
		}
	})
}

// secret is a new random token.
func secret() string {
	b := make([]byte, 24)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// loopback tells whether host names this computer.
func loopback(host string) bool {
	return host == "localhost" || net.ParseIP(strings.Trim(host, "[]")).IsLoopback()
}

// local refuses what another site's page could make a browser send: a request addressed to a name other than
// this computer's, as when a site's name is made to point here, and a request that says it comes from another
// site's page. sigod app answers the browser of this computer's person, and programs on this computer. A
// browser names no origin on some plain reads: those are answered, and the answer's Cross-Origin-Resource-Policy
// has the browser keep it from the other site's page.
func (a *app) local(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if name, _, err := net.SplitHostPort(host); err == nil {
			host = name
		}
		foreign := !loopback(host)
		for _, origin := range r.Header.Values("Origin") {
			foreign = foreign || origin != "http://"+r.Host
		}
		if foreign {
			a.log.Warn("refused a request that was not this computer's own", "method", r.Method, "path", r.URL.Path)
			http.Error(w, "sigod app answers only this computer", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	})
}

// openBrowser opens an address in the person's browser.
func openBrowser(address string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", address)
	case "darwin":
		cmd = exec.Command("open", address)
	default:
		cmd = exec.Command("xdg-open", address)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

// pagePolicy lets the page load only its own files and talk only to sigod.
const pagePolicy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src data:; " +
	"base-uri 'none'; form-action 'none'; frame-ancestors 'none'"

type (
	// openState is what sigod app tells anyone on this computer: no account, no person's data.
	openState struct {
		Sigod    string `json:"sigod"` // the version
		SIGO     string `json:"sigo"`  // SIGO's address
		Real     bool   `json:"real"`  // whether that is SIGO itself, and not a pretend one
		SignedIn bool   `json:"signedIn"`
		Proof    string `json:"proof,omitempty"` // to a caller that sent a number: that this is the sigod of the note
	}
	appOut struct {
		CacheControl string `header:"Cache-Control"` // the browser keeps none of it
		Body         struct {
			User    string    `json:"user" doc:"The SIGO user sigod is signed in with."`
			Program string    `json:"program" doc:"This program's path, for an AI client's configuration."`
			Imports []Preview `json:"imports" doc:"Every prepared import sigod remembers, the newest first."`
		}
	}
	rowsOut struct {
		CacheControl string `header:"Cache-Control"`
		Body         struct {
			Columns []string   `json:"columns" doc:"The fields some row fills, as the import's rows name them."`
			Rows    [][]string `json:"rows" doc:"Each row's values, one for each column. A list is joined with commas."`
		}
	}
	none struct{}
)

// routes adds the page, the two things it does before it has a token, and the operations it uses with the
// approver's token, which are neither in the OpenAPI document nor MCP tools.
func (a *app) routes() {
	a.trying = make(chan struct{}, 1)
	file := func(pattern, name, contentType string) {
		b, err := pageFiles.ReadFile("page/" + name)
		if err != nil {
			panic(err)
		}
		a.s.mux.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			h := w.Header()
			h.Set("Content-Type", contentType)
			h.Set("Content-Security-Policy", pagePolicy)
			h.Set("X-Content-Type-Options", "nosniff")
			h.Set("Referrer-Policy", "no-referrer")
			h.Set("Cross-Origin-Resource-Policy", "same-origin")
			h.Set("Cache-Control", "no-store")
			w.Write(b)
		})
	}
	file("GET /{$}", "index.html", "text/html; charset=utf-8")
	file("GET /app.css", "app.css", "text/css; charset=utf-8")
	file("GET /app.js", "app.js", "text/javascript; charset=utf-8")
	a.s.mux.HandleFunc("GET /app/state", func(w http.ResponseWriter, r *http.Request) {
		_, err := a.s.sigo()
		st := openState{Sigod: version(), SIGO: a.base, Real: a.base == realSIGO, SignedIn: err == nil}
		if n := r.URL.Query().Get("n"); n != "" && len(n) <= 64 {
			st.Proof = proof(a.s.reader, n)
		}
		answer(w, http.StatusOK, st)
	})
	a.s.mux.HandleFunc("POST /app/sign-in", a.signIn)
	// The page asks these two every few seconds, and a log of them would hide the rest.
	a.s.unlogged = func(r *http.Request) bool {
		return r.Method == http.MethodGet && (r.URL.Path == "/app/state" || r.URL.Path == "/v1/app")
	}

	op := func(id, method, path string) huma.Operation {
		return huma.Operation{OperationID: id, Method: method, Path: path, Hidden: true, Metadata: map[string]any{approve: true}}
	}
	add(a.s, op("app", http.MethodGet, "/v1/app"), false, func(ctx context.Context, in *none) (*appOut, error) {
		c, err := a.s.sigo()
		if err != nil {
			return nil, err
		}
		out := &appOut{CacheControl: "no-store"}
		out.Body.User, out.Body.Program, out.Body.Imports = c.User(), program(), a.s.imports.list()
		return out, nil
	})
	add(a.s, op("app-import-rows", http.MethodGet, "/v1/imports/{id}/rows"), false, func(ctx context.Context, in *idIn) (*rowsOut, error) {
		p, err := a.s.imports.get(in.ID)
		if err != nil {
			return nil, err
		}
		if p.file == nil {
			return nil, huma.Error404NotFound("the rows were sent, and sigod keeps no copy")
		}
		out := &rowsOut{CacheControl: "no-store"}
		out.Body.Columns, out.Body.Rows = p.cols, p.cells
		return out, nil
	})
	add(a.s, op("app-sign-out", http.MethodPost, "/v1/app/sign-out"), false, a.signOut)
	add(a.s, op("app-quit", http.MethodPost, "/v1/app/quit"), false, func(ctx context.Context, in *none) (*none, error) {
		// Stopping waits for this answer, and for an import on its way; then sigod signs out of SIGO.
		a.quit()
		return &none{}, nil
	})
}

// answer writes v as JSON, never to be kept, and for no page of another site.
func answer(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// signIn gives the approver's token to a page where somebody typed the SIGO account, once SIGO has taken that
// account: sigod compares no password itself. Signed in already, sigod goes on with the session it has, and the
// one SIGO opened for the check is closed. sigod keeps the account in memory only, to sign in again when SIGO's
// session ends, and logs neither part of it.
func (a *app) signIn(w http.ResponseWriter, r *http.Request) {
	type refusal struct {
		Detail string `json:"detail"`
		SIGO   string `json:"sigo,omitempty"` // SIGO's own words, for the person who typed the account
	}
	// A page of another site cannot send JSON here without asking first, and sigod does not answer that question.
	if t, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); t != "application/json" {
		answer(w, http.StatusUnsupportedMediaType, refusal{Detail: "the account comes as JSON"})
		return
	}
	var in struct{ User, Password string }
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4<<10)).Decode(&in); err != nil || in.User == "" ||
		in.Password == "" || utf8.RuneCountInString(in.User) > 200 || utf8.RuneCountInString(in.Password) > 200 {
		answer(w, http.StatusBadRequest, refusal{Detail: "a user and a password are needed, each of at most 200 characters"})
		return
	}
	// SIGO is asked about one account at a time. A caller that has gone stops waiting for its turn, and so
	// does every caller once sigod is ending: tries hold up neither a sign-out nor the end.
	select {
	case a.trying <- struct{}{}:
		defer func() { <-a.trying }()
	case <-r.Context().Done():
		return
	case <-a.ending:
		answer(w, http.StatusServiceUnavailable, refusal{Detail: "sigod is ending"})
		return
	}
	// A second session of the account might end the one an import is using.
	if _, err := a.s.sigo(); err == nil && a.s.imports.sending() {
		answer(w, http.StatusLocked, refusal{Detail: "an import is on its way to SIGO: sign in on this page once it ends"})
		return
	}
	c, err := web.New(a.base, in.User, in.Password, a.log)
	if err == nil {
		// The try runs to its end even if the page goes away, so that sigod knows whether SIGO has a session.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), time.Minute)
		defer cancel()
		err = c.SignIn(ctx)
	}
	if errors.Is(err, web.ErrSignIn) {
		answer(w, http.StatusForbidden, refusal{Detail: "SIGO did not take the account", SIGO: strings.TrimPrefix(err.Error(), web.ErrSignIn.Error()+": ")})
		return
	}
	var se huma.StatusError
	if errors.As(a.s.httpError(err), &se) {
		answer(w, se.GetStatus(), refusal{Detail: se.Error()})
		return
	}
	a.signing.Lock()
	cur, _ := a.s.sigo()
	if cur == nil {
		a.s.setClient(c)
	}
	token := a.s.person()
	a.signing.Unlock()
	if cur != nil {
		a.leave(c) // sigod goes on with the session it has
		if cur.User() != in.User {
			answer(w, http.StatusConflict, refusal{Detail: "sigod is signed in to SIGO with another account"})
			return
		}
	}
	answer(w, http.StatusOK, map[string]string{"token": token})
}

// leave signs out of SIGO a session that sigod will not use.
func (a *app) leave(c *web.Client) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if err := c.SignOut(ctx); err != nil {
		a.log.Warn("SIGO did not confirm the sign-out", "err", err.Error())
	}
}

// signOut signs out of SIGO. The approver's token and the prepared imports end with the session.
func (a *app) signOut(ctx context.Context, in *none) (*none, error) {
	a.signing.Lock()
	defer a.signing.Unlock()
	c, err := a.s.endSession()
	if err != nil {
		return nil, err
	}
	if c != nil {
		// SIGO is told even if the page goes away.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		if err := c.SignOut(ctx); err != nil {
			a.log.Warn("SIGO did not confirm the sign-out", "err", err.Error())
		}
	}
	return &none{}, nil
}

// program is this program's path, as an AI client must write it to start sigod mcp.
func program() string {
	p, err := os.Executable()
	if err != nil {
		return "sigod"
	}
	if q, err := filepath.EvalSymlinks(p); err == nil {
		p = q
	}
	return p
}

// note is what sigod app leaves on this computer for sigod mcp to find it: its MCP address and the reader's
// token, in a file that only this user reads, removed when sigod app ends. It also tells sigod app, started a
// second time, where the first one is.
type note struct {
	URL   string `json:"url"`
	Token string `json:"token"`
}

// noteDir is the user's configuration directory; tests point it elsewhere.
var noteDir = os.UserConfigDir

func notePath() (string, error) {
	dir, err := noteDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "sigod", "app.json"), nil
}

func writeNote(n note) error {
	p, err := notePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	os.Remove(p) // a new file, so that an older one's permissions do not stay
	return os.WriteFile(p, b, 0o600)
}

// readNote reads the note. Its address is one on this computer, or it is no note of sigod app's: the reader's
// token goes there, and so does the person's browser.
func readNote() (note, error) {
	var n note
	p, err := notePath()
	if err != nil {
		return n, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return n, err
	}
	if json.Unmarshal(b, &n) == nil && n.Token != "" {
		if u, err := url.Parse(n.URL); err == nil && u.Scheme == "http" && loopback(u.Hostname()) && u.Path == "/mcp" {
			return n, nil
		}
	}
	return note{}, errors.New("sigod app's note is not readable")
}

// removeNote removes the note the run with this token left, and no other run's.
func removeNote(token string) {
	if n, err := readNote(); err != nil || n.Token != token {
		return
	}
	if p, err := notePath(); err == nil {
		os.Remove(p)
	}
}

// running tells whether the sigod app that left the note still answers at its address, and where its page is.
// A run that was killed leaves its note, and another program may then hold the port. So this sends a number
// and no token, and takes the answer only with the proof that the note's token is held there.
func running(ctx context.Context, n note) (page string, ok bool) {
	base := strings.TrimSuffix(n.URL, "/mcp")
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	number := secret()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/app/state?n="+number, nil)
	if err != nil {
		return "", false
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return "", false
	}
	defer resp.Body.Close()
	var st openState
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4<<10)).Decode(&st) != nil ||
		!hmac.Equal([]byte(st.Proof), []byte(proof(n.Token, number))) {
		return "", false
	}
	return base + "/", true
}

// proof is what only a holder of token can say about number.
func proof(token, number string) string {
	m := hmac.New(sha256.New, []byte(token))
	m.Write([]byte("sigod app\n" + number))
	return hex.EncodeToString(m.Sum(nil))
}
