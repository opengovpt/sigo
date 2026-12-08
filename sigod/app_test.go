package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/opengovpt/sigo/sigod/internal/fake"
	"github.com/opengovpt/sigo/sigod/internal/web"
)

// The account a person types on the page, and a password SIGO refuses: none may reach a log.
const appUser, appPassword, wrongPassword = "entidade-7391", "senha-certa-7391", "senha-errada-8842"

// Another account SIGO takes.
const otherUser, otherPassword = "outra-entidade-5527", "senha-da-outra-5527"

// testApp starts sigod app's service, as runApp builds it, with a fake SIGO and nobody signed in.
func testApp(t *testing.T) (*app, *fake.SIGO, string, *bytes.Buffer) {
	t.Helper()
	f, err := fake.New(appUser, appPassword)
	if err != nil {
		t.Fatal(err)
	}
	f.Rows["Módulos"] = [][]string{{"UFCD01", "Deveres", "345", "Quantitativa", "7:00", "true"}}
	f.More = map[string]string{otherUser: otherPassword}
	sigoSrv := httptest.NewServer(f)
	t.Cleanup(sigoSrv.Close)
	var log bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug}))
	s, h := newService(nil, reader, approver, logger)
	run, quit := context.WithCancel(context.Background())
	t.Cleanup(quit)
	a := &app{s: s, base: sigoSrv.URL, log: logger, quit: quit, ending: run.Done()}
	a.routes()
	api := httptest.NewServer(a.local(h))
	t.Cleanup(api.Close)
	return a, f, api.URL, &log
}

// enter types an account on the page, and returns the token the page got, if any.
func enter(t *testing.T, api, user, password string) (status int, token string, body []byte) {
	t.Helper()
	status, body = call(t, "POST", api+"/app/sign-in", "", map[string]string{"user": user, "password": password})
	var out struct{ Token string }
	json.Unmarshal(body, &out)
	return status, out.Token, body
}

// clicks counts the clicks the fake SIGO got on a control: form1:ihEntrar signs in, linkSair signs out.
func clicks(f *fake.SIGO, control string) int {
	n := 0
	for _, c := range f.Clicks() {
		if strings.HasSuffix(c.Control, control) {
			n++
		}
	}
	return n
}

const modulesRows = `{"rows": [{"code": "M01", "area": "345", "name": "Deveres", "active": true, "assessment": "QT", "minutes": 90},
	{"code": "M02", "area": "345", "name": "Direitos", "assessment": "SA", "minutes": 30, "description": "Um módulo"}]}`

// prepare prepares an import of two modules, as an AI does.
func prepare(t *testing.T, api string) Preview {
	t.Helper()
	code, b := call(t, "POST", api+"/v1/imports/modules", reader, json.RawMessage(modulesRows))
	var p Preview
	json.Unmarshal(b, &p)
	if code != http.StatusCreated || p.Status != "pending" {
		t.Fatalf("prepare: %d %s", code, b)
	}
	return p
}

// The page gets the token that confirms only for an account SIGO takes now: sigod compares no password itself,
// so it tells nobody on this computer more about a password than SIGO does. Signed in, it goes on with the
// session it has, and gives that session's token to its account only. With nobody signed in, sigod prepares no
// import. Neither the account nor a wrong password reaches a log.
func TestOnlyTheSIGOAccountOpensThePage(t *testing.T) {
	a, f, api, log := testApp(t)
	code, b := call(t, "GET", api+"/app/state", "", nil)
	var st openState
	json.Unmarshal(b, &st)
	if code != 200 || st.SignedIn || st.Sigod == "" || st.Real || st.SIGO == "" {
		t.Fatalf("what sigod tells anyone, before a sign-in: %d %s", code, b)
	}
	if code, b := call(t, "GET", api+"/v1/modules", reader, nil); code != http.StatusConflict || !strings.Contains(string(b), "sigod's page") {
		t.Errorf("a read before signing in: %d %s", code, b)
	}
	// An import waits for the person of the session it was prepared in: with no session, none is prepared.
	if code, b := call(t, "POST", api+"/v1/imports/modules", reader, json.RawMessage(modulesRows)); code != http.StatusConflict || !strings.Contains(string(b), "sigod's page") {
		t.Errorf("preparing an import before signing in: %d %s", code, b)
	}

	code, token, b := enter(t, api, appUser, wrongPassword)
	if code != http.StatusForbidden || token != "" || !strings.Contains(string(b), "Utilizador ou senha inválidos.") || strings.Contains(string(b), wrongPassword) {
		t.Errorf("a password SIGO refuses: %d %s", code, b)
	}
	if code, token, _ := enter(t, api, appUser, ""); code != http.StatusBadRequest || token != "" {
		t.Errorf("no password: %d", code)
	}
	if code, token, _ := enter(t, api, strings.Repeat("u", 201), appPassword); code != http.StatusBadRequest || token != "" {
		t.Errorf("a user of 201 characters: %d", code)
	}
	// What a page of another site can send without asking first is not JSON, and is not read.
	asked := clicks(f, "form1:ihEntrar")
	req, _ := http.NewRequest("POST", api+"/app/sign-in", strings.NewReader(`{"user":"`+appUser+`","password":"`+appPassword+`"}`))
	req.Header.Set("Content-Type", "text/plain")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusUnsupportedMediaType || bytes.Contains(b, []byte(approver)) || clicks(f, "form1:ihEntrar") != asked {
		t.Errorf("an account sent as text: %d %s", resp.StatusCode, b)
	}
	if code, b := call(t, "GET", api+"/app/state", "", nil); code != 200 || !bytes.Contains(b, []byte(`"signedIn":false`)) {
		t.Errorf("after the refusals: %d %s", code, b)
	}

	req, _ = http.NewRequest("POST", api+"/app/sign-in", strings.NewReader(`{"user":"`+appUser+`","password":"`+appPassword+`"}`))
	req.Header.Set("Content-Type", "application/json; charset=utf-8")
	resp, err = http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	b, _ = io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !bytes.Contains(b, []byte(`"token":"`+approver+`"`)) || resp.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("the account SIGO takes: %d, kept as %q", resp.StatusCode, resp.Header.Get("Cache-Control"))
	}
	p := prepare(t, api)
	// What the page reads with its token, the rows among it, is never kept by the browser.
	for _, path := range []string{"/v1/app", "/v1/imports/" + p.ID + "/rows"} {
		req, _ := http.NewRequest("GET", api+path, nil)
		req.Header.Set("Authorization", "Bearer "+approver)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 200 || resp.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %d, kept as %q, want no-store", path, resp.StatusCode, resp.Header.Get("Cache-Control"))
		}
	}
	code, b = call(t, "GET", api+"/app/state", "", nil)
	if code != 200 || !bytes.Contains(b, []byte(`"signedIn":true`)) || bytes.Contains(b, []byte(appUser)) {
		t.Errorf("what sigod tells anyone, signed in: %d %s", code, b)
	}
	var state struct {
		User, Program string
		Imports       []Preview
	}
	code, b = call(t, "GET", api+"/v1/app", approver, nil)
	json.Unmarshal(b, &state)
	if code != 200 || state.User != appUser || state.Program == "" || len(state.Imports) != 1 || state.Imports[0].ID != p.ID {
		t.Fatalf("what sigod tells the page: %d %s", code, b)
	}
	if code, b := call(t, "GET", api+"/v1/modules", reader, nil); code != 200 || !strings.Contains(string(b), "UFCD01") {
		t.Errorf("a read after signing in: %d %s", code, b)
	}

	// The page, opened again, gets the token once SIGO has taken the account again. sigod goes on with the
	// session it had, and the one SIGO opened for the check is closed.
	session, _ := a.s.sigo()
	asked, left := clicks(f, "form1:ihEntrar"), clicks(f, "linkSair")
	if code, token, _ := enter(t, api, appUser, appPassword); code != 200 || token != approver ||
		clicks(f, "form1:ihEntrar") != asked+1 || clicks(f, "linkSair") != left+1 {
		t.Errorf("the same account again: %d, SIGO asked %d times and left %d times, want 1 and 1", code,
			clicks(f, "form1:ihEntrar")-asked, clicks(f, "linkSair")-left)
	}
	// A wrong password is SIGO's to refuse, signed in or not: sigod knows no more about it than SIGO says.
	for _, wrong := range [][2]string{{appUser, wrongPassword}, {otherUser, appPassword}, {appUser, appPassword + "x"}} {
		asked = clicks(f, "form1:ihEntrar")
		code, token, b := enter(t, api, wrong[0], wrong[1])
		if code != http.StatusForbidden || token != "" || bytes.Contains(b, []byte(approver)) ||
			!strings.Contains(string(b), "Utilizador ou senha inválidos.") || clicks(f, "form1:ihEntrar") != asked+1 {
			t.Errorf("an account SIGO refuses, with sigod signed in: %d %s", code, b)
		}
	}
	// Another account that SIGO takes gets no token of this session, and its own session is closed.
	left = clicks(f, "linkSair")
	if code, token, b := enter(t, api, otherUser, otherPassword); code != http.StatusConflict || token != "" ||
		bytes.Contains(b, []byte(approver)) || clicks(f, "linkSair") != left+1 {
		t.Errorf("another account, with sigod signed in: %d %s, SIGO left %d times", code, b, clicks(f, "linkSair")-left)
	}
	if now, _ := a.s.sigo(); now != session || now.User() != appUser {
		t.Error("a later sign-in changed the session sigod has")
	}
	if code, b := call(t, "GET", api+"/v1/modules", reader, nil); code != 200 || !strings.Contains(string(b), "UFCD01") {
		t.Errorf("a read after the later sign-ins: %d %s", code, b)
	}

	code, b = call(t, "POST", api+p.Confirm, approver, nil)
	if im := f.Imports(); code != 200 || !strings.Contains(string(b), `"status":"sent"`) || len(im) != 1 {
		t.Fatalf("confirm after signing in: %d %s, imports %d", code, b, len(im))
	}
	for _, secret := range []string{appUser, appPassword, wrongPassword, otherUser, otherPassword, approver, reader} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

// SIGO is asked about one account at a time, and pages that sign in at once leave one session there. A caller
// that went away stops waiting for its turn, and so does every caller once sigod is ending: tries hold up
// neither the end nor, as they keep no session lock while at SIGO, a sign-out. A second session of the account
// is not opened while an import is on its way.
func TestSignInsTakeTurns(t *testing.T) {
	a, f, api, _ := testApp(t)
	a.trying <- struct{}{} // a try is at SIGO
	first := make(chan string, 1)
	go func() {
		_, token, _ := enter(t, api, appUser, appPassword)
		first <- token
	}()
	select {
	case token := <-first:
		t.Fatalf("a sign-in did not wait for its turn (token: %v)", token != "")
	case <-time.After(300 * time.Millisecond):
	}
	if n := clicks(f, "form1:ihEntrar"); n != 0 {
		t.Fatalf("SIGO was asked %d times while another try was there", n)
	}
	<-a.trying
	if token := <-first; token != approver {
		t.Fatalf("the sign-in, once its turn came: token %q", token)
	}

	var wg sync.WaitGroup
	tokens := make([]string, 6)
	for i := range tokens {
		wg.Go(func() { _, tokens[i], _ = enter(t, api, appUser, appPassword) })
	}
	wg.Wait()
	for _, token := range tokens {
		if token != approver {
			t.Errorf("a page got the token %q", token)
		}
	}
	var order []string
	for _, c := range f.Clicks() {
		if strings.HasSuffix(c.Control, "form1:ihEntrar") {
			order = append(order, "in")
		} else if strings.HasSuffix(c.Control, "linkSair") {
			order = append(order, "out")
		}
	}
	// The session sigod keeps, then each later page's check, closed before the next one starts.
	if want := append([]string{"in"}, slices.Repeat([]string{"in", "out"}, 6)...); !slices.Equal(order, want) {
		t.Errorf("SIGO's sign-ins and sign-outs: %v, want %v", order, want)
	}

	p := a.s.imports.add("modules", 1, []byte("a file"), nil, nil)
	if _, _, err := a.s.begin(p.ID); err != nil {
		t.Fatal(err)
	}
	asked := clicks(f, "form1:ihEntrar")
	if code, token, _ := enter(t, api, appUser, appPassword); code != http.StatusLocked || token != "" || clicks(f, "form1:ihEntrar") != asked {
		t.Errorf("a page opened again while an import is on its way: %d, SIGO asked %d times", code, clicks(f, "form1:ihEntrar")-asked)
	}
	a.s.imports.finish(p.ID, nil, nil)

	a.trying <- struct{}{}
	account := `{"user":"` + appUser + `","password":"` + appPassword + `"}`
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	req := httptest.NewRequest("POST", "/app/sign-in", strings.NewReader(account)).WithContext(gone)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	a.signIn(w, req) // were it to wait for its turn, this would not return
	if w.Body.Len() != 0 || clicks(f, "form1:ihEntrar") != asked {
		t.Errorf("a caller that went away was answered %q, and SIGO asked %d times", w.Body.String(), clicks(f, "form1:ihEntrar")-asked)
	}
	a.quit()
	if code, token, _ := enter(t, api, appUser, appPassword); code != http.StatusServiceUnavailable || token != "" || clicks(f, "form1:ihEntrar") != asked {
		t.Errorf("a sign-in waiting for its turn when sigod ends: %d", code)
	}
}

// The page's files load only from sigod, come under a policy that allows nothing else, are never kept by the
// browser, hold no token and write nothing as markup or into the browser's storage; its operations take the
// approver's token and stay out of the OpenAPI document and of MCP.
func TestThePageLoadsNothingAndKeepsNothing(t *testing.T) {
	_, _, api, _ := testApp(t)
	const policy = "default-src 'none'; script-src 'self'; style-src 'self'; connect-src 'self'; img-src data:; base-uri 'none'; form-action 'none'; frame-ancestors 'none'"
	for path, contentType := range map[string]string{"/": "text/html", "/app.js": "text/javascript", "/app.css": "text/css"} {
		resp, err := http.Get(api + path)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 || !strings.HasPrefix(resp.Header.Get("Content-Type"), contentType) || len(b) == 0 {
			t.Errorf("%s: %d %s, %d bytes", path, resp.StatusCode, resp.Header.Get("Content-Type"), len(b))
		}
		// The browser keeps the file from a page of another site, which can ask for it without saying who asks.
		for name, want := range map[string]string{"Content-Security-Policy": policy, "Cache-Control": "no-store",
			"X-Content-Type-Options": "nosniff", "Referrer-Policy": "no-referrer", "Cross-Origin-Resource-Policy": "same-origin"} {
			if got := resp.Header.Get(name); got != want {
				t.Errorf("%s: %s is %q, want %q", path, name, got, want)
			}
		}
		if bytes.Contains(b, []byte(approver)) || bytes.Contains(b, []byte(reader)) {
			t.Errorf("%s holds a token", path)
		}
		for _, bad := range []string{"https://", "http://", "//cdn", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "eval(",
			"localStorage", "sessionStorage", "indexedDB", "cookie", "location.search", "location.hash", "history.", " onclick", "<script>", "style="} {
			if bytes.Contains(b, []byte(bad)) {
				t.Errorf("%s has %q", path, bad)
			}
		}
	}
	resp, err := http.Get(api + "/app/state")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if got := resp.Header.Get("Cross-Origin-Resource-Policy"); got != "same-origin" {
		t.Errorf("what sigod tells anyone on this computer is, for a page of another site, %q", got)
	}
	for _, op := range []struct{ method, path string }{{"GET", "/v1/app"}, {"GET", "/v1/imports/x/rows"}, {"POST", "/v1/app/sign-out"}, {"POST", "/v1/app/quit"}} {
		if code, _ := call(t, op.method, api+op.path, "", nil); code != http.StatusUnauthorized {
			t.Errorf("%s with no token: %d, want 401", op.path, code)
		}
		if code, _ := call(t, op.method, api+op.path, reader, nil); code != http.StatusForbidden {
			t.Errorf("%s with the reader's token: %d, want 403", op.path, code)
		}
	}
	if code, _ := call(t, "GET", api+"/v1/imports", reader, nil); code == 200 {
		t.Error("the reader's token lists every prepared import")
	}
	_, doc := call(t, "GET", api+"/openapi.json", "", nil)
	if bytes.Contains(doc, []byte("/v1/app")) || bytes.Contains(doc, []byte("/rows")) || bytes.Contains(doc, []byte("/app/")) {
		t.Error("the OpenAPI document has the page's operations")
	}
	cs := mcpSession(t, api)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, tool := range tools.Tools {
		if strings.Contains(tool.Name, "app") || strings.Contains(tool.Name, "rows") || tool.Name == "sigo_get_imports" {
			t.Errorf("an AI has the tool %s", tool.Name)
		}
	}
}

// sigod app answers the browser and the programs of this computer: not a page of another site, and not a
// request addressed to a name that was made to point here.
func TestSigodAppAnswersOnlyThisComputer(t *testing.T) {
	_, f, api, _ := testApp(t)
	send := func(method, path, host, origin, token string, body string) int {
		t.Helper()
		req, _ := http.NewRequest(method, api+path, strings.NewReader(body))
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if host != "" {
			req.Host = host
		}
		if origin != "" {
			for _, o := range strings.Split(origin, ",") {
				req.Header.Add("Origin", o)
			}
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	account := `{"user":"` + appUser + `","password":"` + appPassword + `"}`
	_, port, _ := net.SplitHostPort(strings.TrimPrefix(api, "http://"))
	for _, c := range []struct{ what, host, origin string }{
		{"a name made to point here", "sigod.example.org:" + port, ""},
		{"a name made to point here, and its own page", "sigod.example.org:" + port, "http://sigod.example.org:" + port},
		{"another site's page", "", "https://example.org"},
		{"a page of another program on this computer", "", "http://127.0.0.1:1"},
		{"a page with no address", "", "null"},
		{"the page's origin and then another", "", "http://" + strings.TrimPrefix(api, "http://") + ",https://example.org"},
	} {
		if code := send("POST", "/app/sign-in", c.host, c.origin, "", account); code != http.StatusForbidden {
			t.Errorf("a sign-in from %s: %d, want 403", c.what, code)
		}
		if code := send("GET", "/app/state", c.host, c.origin, "", ""); code != http.StatusForbidden {
			t.Errorf("a question from %s: %d, want 403", c.what, code)
		}
		if code := send("GET", "/v1/modules", c.host, c.origin, reader, ""); code != http.StatusForbidden {
			t.Errorf("a read from %s: %d, want 403", c.what, code)
		}
	}
	if n := clicks(f, "form1:ihEntrar"); n != 0 {
		t.Errorf("a refused sign-in reached SIGO %d times", n)
	}
	host := strings.TrimPrefix(api, "http://")
	for _, c := range []struct{ what, host, origin string }{
		{"the page", "", "http://" + host}, {"a program", "", ""}, {"the page, by this computer's name", "localhost:" + port, "http://localhost:" + port}} {
		if code := send("GET", "/app/state", c.host, c.origin, "", ""); code != 200 {
			t.Errorf("a question from %s: %d, want 200", c.what, code)
		}
	}
	if code := send("POST", "/app/sign-in", "", "http://"+host, "", account); code != 200 {
		t.Errorf("a sign-in from the page: %d, want 200", code)
	}
}

// Signing out ends what the session gave: the page's token, the prepared imports and SIGO's session, which no
// read that was waiting opens again. SIGO is told even if the page went away.
func TestSigningOutEndsWhatThePageHeld(t *testing.T) {
	a, f, api, _ := testApp(t)
	if code, token, _ := enter(t, api, appUser, appPassword); code != 200 || token != approver {
		t.Fatalf("signing in: %d", code)
	}
	p := prepare(t, api)
	session, _ := a.s.sigo()
	if code, _ := call(t, "POST", api+"/v1/app/sign-out", approver, nil); code != http.StatusNoContent {
		t.Fatalf("signing out: %d", code)
	}
	if n := clicks(f, "linkSair"); n != 1 {
		t.Errorf("sigod signed out of SIGO %d times, want 1", n)
	}
	if code, _ := call(t, "GET", api+"/v1/app", approver, nil); code != http.StatusUnauthorized {
		t.Errorf("the page's token after signing out: %d, want 401", code)
	}
	if code, _ := call(t, "POST", api+p.Confirm, approver, nil); code != http.StatusUnauthorized {
		t.Errorf("a confirmation with the page's token after signing out: %d, want 401", code)
	}
	if code, _ := call(t, "GET", api+"/v1/imports/"+p.ID, reader, nil); code != http.StatusNotFound {
		t.Errorf("an import prepared before signing out: %d, want 404", code)
	}
	if code, _ := call(t, "GET", api+"/v1/modules", reader, nil); code != http.StatusConflict {
		t.Errorf("a read after signing out: %d, want 409", code)
	}
	if code, _ := call(t, "POST", api+"/v1/imports/modules", reader, json.RawMessage(modulesRows)); code != http.StatusConflict {
		t.Errorf("preparing an import after signing out: %d, want 409: it would wait for the next account's person", code)
	}
	asked := clicks(f, "form1:ihEntrar")
	if _, err := session.Search(context.Background(), "Módulos", nil); !errors.Is(err, web.ErrSignedOut) || clicks(f, "form1:ihEntrar") != asked {
		t.Errorf("a read that waited for the sign-out: %v, and SIGO was asked to sign in %d times", err, clicks(f, "form1:ihEntrar")-asked)
	}
	if err := a.s.httpError(web.ErrSignedOut); !strings.Contains(err.Error(), "sigod's page") {
		t.Errorf("that read's answer: %v", err)
	}

	code, token, _ := enter(t, api, appUser, appPassword)
	if code != 200 || len(token) < 24 || token == approver {
		t.Fatalf("signing in again: %d, and the token is a new one: %v", code, token != approver)
	}
	if code, b := call(t, "GET", api+"/v1/app", token, nil); code != 200 || !bytes.Contains(b, []byte(`"imports":[]`)) {
		t.Errorf("the page after signing in again: %d %s", code, b)
	}
	gone, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := a.signOut(gone, nil); err != nil || clicks(f, "linkSair") != 2 {
		t.Errorf("signing out from a page that went away: %v, SIGO told %d times, want 2", err, clicks(f, "linkSair"))
	}
	if code, _ := call(t, "POST", api+"/v1/app/sign-out", token, nil); code != http.StatusUnauthorized {
		t.Errorf("signing out twice: %d, want 401", code)
	}
}

// The person who confirms reads the rows first, with every switch said; an AI does not read them back, and
// sigod drops them once sent. The page's list leaves out a file SIGO sent back, which is read with its import.
func TestAPersonReadsAnImportsRows(t *testing.T) {
	a, _, api, _ := testApp(t)
	enter(t, api, appUser, appPassword)
	first, second := prepare(t, api), prepare(t, api)
	if code, _ := call(t, "GET", api+"/v1/imports/"+first.ID+"/rows", reader, nil); code != http.StatusForbidden {
		t.Errorf("the rows with the reader's token: %d, want 403", code)
	}
	code, b := call(t, "GET", api+"/v1/imports/"+first.ID+"/rows", approver, nil)
	var table struct {
		Columns []string
		Rows    [][]string
	}
	json.Unmarshal(b, &table)
	wantColumns := []string{"code", "area", "name", "active", "assessment", "minutes", "description"}
	wantRows := [][]string{{"M01", "345", "Deveres", "true", "QT", "90", ""}, {"M02", "345", "Direitos", "false", "SA", "30", "Um módulo"}}
	if code != 200 || !slices.Equal(table.Columns, wantColumns) || len(table.Rows) != 2 || !slices.Equal(table.Rows[0], wantRows[0]) || !slices.Equal(table.Rows[1], wantRows[1]) {
		t.Fatalf("the rows: %d %s", code, b)
	}
	if code, _ := call(t, "POST", api+first.Confirm, approver, nil); code != 200 {
		t.Fatalf("confirm: %d", code)
	}
	if code, _ := call(t, "GET", api+"/v1/imports/"+first.ID+"/rows", approver, nil); code != http.StatusNotFound {
		t.Errorf("the rows after sending: %d, want 404", code)
	}
	a.s.begin(second.ID)
	a.s.imports.finish(second.ID, &web.Answer{File: []byte("rows SIGO refused"), FileName: "recusadas.xlsx"}, nil)
	var state struct{ Imports []Preview }
	_, b = call(t, "GET", api+"/v1/app", approver, nil)
	json.Unmarshal(b, &state)
	if len(state.Imports) != 2 {
		t.Fatalf("the page's imports: %s", b)
	}
	for _, p := range state.Imports {
		if p.Status != "sent" || p.SIGO == nil || p.SIGO.File != nil || (p.ID == second.ID && p.SIGO.FileName != "recusadas.xlsx") {
			t.Errorf("in the page's list: %+v, SIGO's answer %+v", p, p.SIGO)
		}
	}
	_, b = call(t, "GET", api+"/v1/imports/"+second.ID, approver, nil)
	var whole Preview
	json.Unmarshal(b, &whole)
	if whole.SIGO == nil || string(whole.SIGO.File) != "rows SIGO refused" {
		t.Errorf("the import, read alone, lacks the file SIGO sent back: %s", b)
	}
}

// Signing out waits for an import that is on its way.
func TestSigningOutWaitsForAnImportOnItsWay(t *testing.T) {
	a, _, api, _ := testApp(t)
	enter(t, api, appUser, appPassword)
	p := a.s.imports.add("modules", 1, []byte("a file"), nil, nil)
	if _, _, err := a.s.begin(p.ID); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(t, "POST", api+"/v1/app/sign-out", approver, nil); code != http.StatusConflict {
		t.Errorf("signing out while an import is on its way: %d, want 409", code)
	}
	if _, err := a.s.sigo(); err != nil {
		t.Error("the refused sign-out dropped the session")
	}
	if code, _ := call(t, "GET", api+"/v1/app", approver, nil); code != 200 {
		t.Errorf("the refused sign-out ended the page's token: %d", code)
	}
	a.s.imports.finish(p.ID, nil, nil)
	if code, _ := call(t, "POST", api+"/v1/app/sign-out", approver, nil); code != http.StatusNoContent {
		t.Errorf("signing out once it ended: %d, want 204", code)
	}
}

// Terminar o sigod, on the page, stops sigod; only a person's token does.
func TestThePageStopsSigod(t *testing.T) {
	a, _, api, _ := testApp(t)
	stopped := make(chan struct{})
	a.quit = func() { close(stopped) }
	enter(t, api, appUser, appPassword)
	if code, _ := call(t, "POST", api+"/v1/app/quit", reader, nil); code != http.StatusForbidden {
		t.Fatalf("stopping with the reader's token: %d, want 403", code)
	}
	if code, _ := call(t, "POST", api+"/v1/app/quit", approver, nil); code != http.StatusNoContent {
		t.Fatalf("stopping: %d", code)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("sigod did not stop")
	}
}

// notesIn keeps sigod app's note in a directory of the test's.
func notesIn(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	noteDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { noteDir = os.UserConfigDir })
	return dir
}

// sigod mcp finds sigod app by the note it leaves, which only this user reads, which names this computer
// only, and which goes when sigod ends.
func TestTheRelayFindsSigodAppByItsNote(t *testing.T) {
	dir := notesIn(t)
	t.Setenv("SIGOD_TOKEN", "")
	if err := stdio(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "sigod app is not running") {
		t.Errorf("the relay with no note: %v", err)
	}
	want := note{URL: "http://127.0.0.1:8080/mcp", Token: reader}
	if err := writeNote(want); err != nil {
		t.Fatal(err)
	}
	path, _ := notePath()
	if runtime.GOOS != "windows" {
		os.Chmod(path, 0o644) // as a run that was killed might have left it
	}
	if err := writeNote(want); err != nil {
		t.Fatalf("a second sigod app, after one that did not remove its note: %v", err)
	}
	if runtime.GOOS != "windows" {
		if fi, err := os.Stat(path); err != nil || fi.Mode().Perm() != 0o600 {
			t.Errorf("the note: %v, mode %v, want 0600", err, fi.Mode().Perm())
		}
		if fi, err := os.Stat(filepath.Join(dir, "sigod")); err != nil || fi.Mode().Perm() != 0o700 {
			t.Errorf("the note's directory: %v, mode %v, want 0700", err, fi.Mode().Perm())
		}
	}
	if got, err := readNote(); err != nil || got != want {
		t.Errorf("the note read back: %+v, %v", got, err)
	}
	removeNote("another run's token")
	if _, err := readNote(); err != nil {
		t.Error("a run removed a note that was not its own")
	}
	removeNote(want.Token)
	if _, err := readNote(); err == nil {
		t.Error("the note is still there after sigod app ended")
	}
	// The reader's token goes where the note says, and so does the person's browser: only to this computer.
	for _, elsewhere := range []string{"https://example.org/mcp", "http://192.0.2.1:8080/mcp", "http://example.org:8080/mcp", "http://127.0.0.1:8080/",
		"file://localhost/mcp", "https://127.0.0.1:8080/mcp", ""} {
		b, _ := json.Marshal(note{URL: elsewhere, Token: reader})
		os.WriteFile(path, b, 0o600)
		if n, err := readNote(); err == nil {
			t.Errorf("a note that names %q was read: %+v", elsewhere, n)
		}
	}
}

// sigod mcp asks where sigod app is before each request, so an AI client left open goes on working when the
// person starts sigod again, with its new token and perhaps a new port.
func TestTheRelayFollowsSigodAppStartedAgain(t *testing.T) {
	notesIn(t)
	start := func(token string) *httptest.Server {
		s, h := newService(nil, token, approver, slog.New(slog.DiscardHandler))
		a := &app{s: s, base: "http://127.0.0.1:1", log: s.log}
		a.routes()
		srv := httptest.NewServer(a.local(h))
		t.Cleanup(srv.Close)
		if err := writeNote(note{URL: srv.URL + "/mcp", Token: token}); err != nil {
			t.Fatal(err)
		}
		return srv
	}
	first := start("the-first-run's-reader-token-0123")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serverSide, clientSide := mcp.NewInMemoryTransports()
	go relay(ctx, fromNote, serverSide)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "0"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	list := func() (*mcp.CallToolResult, error) {
		return cs.CallTool(ctx, &mcp.CallToolParams{Name: "sigo_get_list", Arguments: map[string]any{"name": "regimes"}})
	}
	if res, err := list(); err != nil || res.IsError {
		t.Fatalf("a tool, with sigod app running: %v %+v", err, res)
	}
	first.Close()
	removeNote("the-first-run's-reader-token-0123")
	if res, err := list(); err == nil && !res.IsError {
		t.Fatal("a tool answered with no sigod app running")
	}
	start("the-second-run's-reader-token-0123")
	if res, err := list(); err != nil || res.IsError {
		t.Fatalf("a tool, after sigod app started again: %v %+v", err, res)
	}
}

// sigod app opens to this computer only: its page confirms imports.
func TestSigodAppListensOnlyOnThisComputer(t *testing.T) {
	notesIn(t)
	for _, addr := range []string{"0.0.0.0:0", "192.0.2.1:8080", ":8080", "example.org:80"} {
		// Were it to listen, it would do so until this ends, and return no error.
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		err := runApp(ctx, slog.New(slog.DiscardHandler), []string{"-no-browser", "-addr", addr}, io.Discard)
		cancel()
		if err == nil || !strings.Contains(err.Error(), "only on this computer") {
			t.Errorf("-addr %s: %v", addr, err)
		}
	}
}

// written is what sigod app told the person, read while it runs.
type written struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (w *written) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.Write(p)
}

func (w *written) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.b.String()
}

// startApp runs sigod app as a person starts it, with SIGO at an address, and returns its page's address, what
// it told the person, its log, and what ends it.
func startApp(t *testing.T, sigo string) (api string, out, log *written, end func()) {
	t.Helper()
	out, log = &written{}, &written{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	ended := make(chan error, 1)
	go func() {
		ended <- runApp(ctx, slog.New(slog.NewTextHandler(log, nil)), []string{"-no-browser", "-sigo", sigo}, out)
	}()
	address := regexp.MustCompile(`http://127\.0\.0\.1:\d+/`)
	for deadline := time.Now().Add(5 * time.Second); api == ""; api = strings.TrimSuffix(address.FindString(out.String()), "/") {
		select {
		case err := <-ended:
			t.Fatalf("sigod app ended at once: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("no address within 5 s: %q", out.String())
		}
	}
	return api, out, log, func() {
		t.Helper()
		cancel()
		select {
		case err := <-ended:
			if err != nil {
				t.Fatalf("sigod app ended with: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("sigod app did not end")
		}
	}
}

// listenAt has sigod app listen at an address, when no -addr says another.
func listenAt(t *testing.T, addr string) {
	t.Helper()
	usual := appAddr
	appAddr = addr
	t.Cleanup(func() { appAddr = usual })
}

// What sigod app serves is behind the guard that answers only this computer, and its end signs out of SIGO.
func TestTheEndOfSigodAppSignsOutOfSIGO(t *testing.T) {
	notesIn(t)
	listenAt(t, "127.0.0.1:0")
	f, err := fake.New(appUser, appPassword)
	if err != nil {
		t.Fatal(err)
	}
	sigoSrv := httptest.NewServer(f)
	t.Cleanup(sigoSrv.Close)
	api, _, _, end := startApp(t, sigoSrv.URL)
	req, _ := http.NewRequest("GET", api+"/app/state", nil)
	req.Host = "sigod.example.org"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Errorf("a request to a name made to point here: %d, want 403", resp.StatusCode)
	}
	if code, token, _ := enter(t, api, appUser, appPassword); code != 200 || len(token) < 24 {
		t.Fatalf("signing in: %d", code)
	}
	end()
	if in, out := clicks(f, "form1:ihEntrar"), clicks(f, "linkSair"); in != 1 || out != 1 {
		t.Errorf("SIGO saw %d sign-ins and %d sign-outs, want 1 and 1", in, out)
	}
}

// A run that was killed leaves its note, and another program may then hold its port, saying what sigod says.
// Neither sigod mcp nor a second start takes it for sigod: it gets no token, and no person is sent to it.
func TestAKilledRunsNoteLeadsToNoOtherProgram(t *testing.T) {
	notesIn(t)
	listenAt(t, "127.0.0.1:0")
	const token = "the-killed-run's-reader-token-0123"
	var mu sync.Mutex
	var got []string
	again := false
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		got = append(got, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		// It answers the number without the note's token or, later, with what the killed run once answered.
		said := proof("another-program's-guess", r.URL.Query().Get("n"))
		if again {
			said = proof(token, "a-number-the-killed-run-was-asked")
		}
		mu.Unlock()
		answer(w, 200, openState{Sigod: version(), SIGO: realSIGO, Real: true, Proof: said})
	}))
	defer other.Close()
	left := note{URL: other.URL + "/mcp", Token: token}
	if err := writeNote(left); err != nil {
		t.Fatal(err)
	}
	if _, ok := running(context.Background(), left); ok {
		t.Error("another program on the note's port counts as a running sigod")
	}
	mu.Lock()
	again = true
	mu.Unlock()
	if _, ok := running(context.Background(), left); ok {
		t.Error("an answer the killed run once gave, said again, counts as a running sigod")
	}
	if n, err := fromNote(); err == nil || n.Token != "" || !strings.Contains(err.Error(), "sigod app is not running") {
		t.Errorf("sigod mcp, with another program on the note's port: %v", err)
	}
	api, out, _, end := startApp(t, "http://127.0.0.1:1")
	if strings.Contains(out.String(), "já estava aberto") || api == other.URL {
		t.Errorf("a start after a killed run sent the person to the other program: %q", out.String())
	}
	if n, err := readNote(); err != nil || n.URL != api+"/mcp" || n.Token == left.Token {
		t.Errorf("the note after that start: %v, address %q", err, n.URL)
	}
	if n, err := fromNote(); err != nil || n.URL != api+"/mcp" {
		t.Errorf("sigod mcp, with sigod app running again: %v", err)
	}
	end()
	mu.Lock()
	defer mu.Unlock()
	if len(got) == 0 {
		t.Error("the other program was never asked")
	}
	for _, g := range got {
		if g != "GET /app/state " {
			t.Errorf("the other program got %q", g)
		}
	}
}

// sigod app, started with its usual port taken, takes a free one, tells the person the page's address, reads
// no account and no token from its environment and leaves none there, leaves the note for sigod mcp, logs none
// of what its page asks every few seconds, and on its end removes the note. Started a second time, it shows
// the first one's page and ends.
func TestSigodAppRunsWithNothingSet(t *testing.T) {
	notesIn(t)
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	listenAt(t, taken.Addr().String())
	inherited := []string{"SIGO_USER", "SIGO_PASSWORD", "SIGOD_TOKEN", "SIGOD_APPROVER_TOKEN"}
	for _, name := range inherited {
		t.Setenv(name, "from-the-environment-0123456789-"+name)
	}
	api, out, log, end := startApp(t, "http://127.0.0.1:1")
	if api == "http://"+taken.Addr().String() {
		t.Fatal("sigod app says it listens on the port another program holds")
	}
	if strings.ContainsAny(strings.TrimPrefix(out.String(), "\n"), "?#") || !strings.Contains(out.String(), "está aberto em "+api+"/") {
		t.Errorf("sigod app said: %q", out.String())
	}
	for _, name := range inherited {
		if v := os.Getenv(name); v != "" {
			t.Errorf("%s is still in the environment, for the browser to inherit", name)
		}
	}
	if code, b := call(t, "GET", api+"/", "", nil); code != 200 || !bytes.Contains(b, []byte("app.js")) {
		t.Fatalf("the page: %d", code)
	}
	if code, b := call(t, "GET", api+"/app/state", "", nil); code != 200 || !bytes.Contains(b, []byte(`"signedIn":false`)) {
		t.Errorf("an account in the environment signed sigod app in: %d %s", code, b)
	}
	n, err := readNote()
	if err != nil || n.URL != api+"/mcp" || len(n.Token) < 24 {
		t.Fatalf("the note: %v, address %q", err, n.URL)
	}
	if code, _ := call(t, "GET", api+"/v1/lists/regimes", n.Token, nil); code != 200 {
		t.Errorf("the note's token does not read: %d", code)
	}
	for _, token := range append(inherited, n.Token, "from-the-environment-0123456789-SIGOD_APPROVER_TOKEN") {
		if code, _ := call(t, "GET", api+"/v1/app", token, nil); code == 200 {
			t.Errorf("the page's operations open to %q", token)
		}
	}
	// Started a second time, sigod app says where the first one's page is, and ends: one sigod, one note.
	var second written
	brief, stop := context.WithTimeout(context.Background(), 5*time.Second) // were it to serve, it would until this ends
	err = runApp(brief, slog.New(slog.DiscardHandler), []string{"-no-browser", "-sigo", "http://127.0.0.1:1"}, &second)
	served := brief.Err() != nil
	stop()
	if err != nil || served {
		t.Fatalf("a second start: %v, and it served: %v", err, served)
	}
	if !strings.Contains(second.String(), "já estava aberto em "+api+"/") {
		t.Errorf("a second start said: %q", second.String())
	}
	if still, err := readNote(); err != nil || still != n {
		t.Errorf("a second start changed the note: %v", err)
	}
	end()
	if _, err := readNote(); err == nil {
		t.Error("the note is still there")
	}
	// What a killed run leaves does not stop the next one, when nothing answers there.
	if _, ok := running(context.Background(), n); ok {
		t.Error("a note with no sigod behind it counts as a running sigod")
	}
	if strings.Contains(log.String(), n.Token) || strings.Contains(log.String(), "from-the-environment") {
		t.Error("the log holds a token")
	}
	if strings.Contains(log.String(), "path=/app/state ") || !strings.Contains(log.String(), "path=/v1/app status=403") || !strings.Contains(log.String(), "path=/v1/lists/regimes status=200") {
		t.Errorf("the log has what the page asks every few seconds, or lacks a refusal or a read:\n%s", log.String())
	}
}
