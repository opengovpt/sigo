package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

const testPage = `<html><body>
<form id="form1" action="/areareservada/faces/x.jsp;jsessionid=abc" method="post">
<input type="hidden" name="form1_hidden" value="form1_hidden">
<input type="hidden" name="javax.faces.ViewState" value="vs1">
<input type="text" name="form1:tfNif" value="">
<input type="password" name="form1:pfSenha" value="">
<a id="form1:ihPesquisar" href="#" onclick="return hyperlink_submit(this, 'form1', null);">Pesquisar</a>
<a id="form1:ihApagar" href="#" onclick="return hyperlink_submit(this, 'form1', null);">Apagar</a>
</form>
<form id="form_excel" action="/areareservada/faces/x.jsp" method="post" enctype="multipart/form-data">
<input type="hidden" name="com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer" value="">
<input type="file" name="form_excel:fileUploadExcel">
<a id="form_excel:ihUpload" href="#" onclick="document.forms['form_excel']['com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer'].value='form_excel:ihUpload';document.forms['form_excel'].submit(); return false;">Gravar</a>
<input type="hidden" name="form_excel_hidden" value="form_excel_hidden">
</form></body></html>`

// recorder is a server that records every request reaching it and always answers testPage. Like SIGO, it
// sends /areareservada/faces/… on to /… with the same method and body.
type recorder struct {
	mu   sync.Mutex
	seen []string       // the requests it answered with the page
	hits map[string]int // every request, redirected or not, by method and path
}

func (rec *recorder) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rec.mu.Lock()
	if rec.hits == nil {
		rec.hits = map[string]int{}
	}
	rec.hits[r.Method+" "+strings.Split(r.URL.Path, ";")[0]]++
	rec.mu.Unlock()
	if p, ok := strings.CutPrefix(r.URL.Path, "/areareservada/faces"); ok {
		http.Redirect(w, r, p, http.StatusTemporaryRedirect)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/loop.jsp") {
		http.Redirect(w, r, "/areareservada/faces/loop.jsp", http.StatusTemporaryRedirect)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/away.jsp") {
		http.Redirect(w, r, "http://elsewhere.invalid/x.jsp", http.StatusTemporaryRedirect)
		return
	}
	b, _ := io.ReadAll(r.Body)
	rec.mu.Lock()
	rec.seen = append(rec.seen, r.Method+" "+r.URL.Path+" "+string(b))
	rec.mu.Unlock()
	w.Header().Set("Content-Type", "text/html")
	io.WriteString(w, testPage)
}

func (rec *recorder) count() int {
	rec.mu.Lock()
	defer rec.mu.Unlock()
	return len(rec.seen)
}

func testClient(t *testing.T) (*Client, *recorder, *Page) {
	t.Helper()
	rec := &recorder{}
	srv := httptest.NewServer(rec)
	t.Cleanup(srv.Close)
	c, err := New(srv.URL, "u", "p", nil)
	if err != nil {
		t.Fatal(err)
	}
	p, err := c.fetch(context.Background(), srv.URL+"/x.jsp")
	if err != nil {
		t.Fatal(err)
	}
	return c, rec, p
}

func refused(t *testing.T, err error, what string) {
	t.Helper()
	if !errors.Is(err, ErrRefused) {
		t.Errorf("%s: got %v, want ErrRefused", what, err)
	}
}

func TestOnlyGETAndHEADLeaveWithoutAClick(t *testing.T) {
	c, rec, p := testClient(t)
	before := rec.count()
	for _, m := range []string{"POST", "PUT", "DELETE", "PATCH"} {
		req, _ := http.NewRequest(m, p.URL.String(), strings.NewReader("form1_hidden=form1_hidden"))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_, err := c.hc.Do(req)
		refused(t, err, m)
	}
	req, _ := http.NewRequest("GET", p.URL.String(), strings.NewReader("a=b"))
	_, err := c.hc.Do(req)
	refused(t, err, "a GET with a body")
	_, err = c.hc.Get("http://elsewhere.invalid/")
	refused(t, err, "a GET elsewhere")
	if rec.count() != before {
		t.Fatalf("%d requests reached the server", rec.count()-before)
	}
	if _, err := c.hc.Get(p.URL.String()); err != nil {
		t.Fatal(err)
	}
}

func TestAClickCarriesTheFormAsSIGORenderedIt(t *testing.T) {
	c, rec, p := testClient(t)
	ctx := context.Background()
	form1 := p.Form("form1")
	_, search, _ := p.Find("form1:ihPesquisar")
	if _, err := c.click(ctx, form1, search, map[string]string{"form1:tfNif": "123456789"}, nil); err != nil {
		t.Fatalf("a search: %v", err)
	}
	last := rec.seen[len(rec.seen)-1]
	if !strings.HasPrefix(last, "POST /x.jsp") || !strings.Contains(last, "form1%3AihPesquisar_submittedField=form1%3AihPesquisar") {
		t.Fatalf("the search reached the server as %q", last)
	}
	before := rec.count()
	_, del, _ := p.Find("form1:ihApagar")
	_, err := c.click(ctx, form1, del, nil, nil)
	refused(t, err, "a control sigod does not read with")
	_, err = c.click(ctx, form1, search, map[string]string{"javax.faces.ViewState": "other"}, nil)
	refused(t, err, "a hidden field as a filter")
	_, err = c.click(ctx, form1, search, map[string]string{"form1:pfSenha": "x"}, nil)
	refused(t, err, "a password outside the sign-in")

	// Requests that do not match their permit: built by hand, as a bug elsewhere might.
	base := func(body string, change func(*permit), method ...string) error {
		p := &permit{path: "/areareservada/faces/x.jsp", control: "form1:ihPesquisar",
			marker:   url.Values{"form1:ihPesquisar_submittedField": {"form1:ihPesquisar"}},
			rendered: url.Values{"form1_hidden": {"form1_hidden"}, "javax.faces.ViewState": {"vs1"}, "form1:tfNif": {""}},
			types:    map[string]string{"form1_hidden": "hidden", "javax.faces.ViewState": "hidden", "form1:tfNif": "text"},
			filters:  map[string]bool{}}
		if change != nil {
			change(p)
		}
		m := "POST"
		if len(method) > 0 {
			m = method[0]
		}
		req, _ := http.NewRequestWithContext(context.WithValue(ctx, permitKey{}, p), m, form1.Action, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		_, err := c.hc.Do(req)
		return err
	}
	ok := "form1_hidden=form1_hidden&javax.faces.ViewState=vs1&form1%3AtfNif=&form1%3AihPesquisar_submittedField=form1%3AihPesquisar"
	if err := base(ok, nil); err != nil {
		t.Fatalf("the hand-built search: %v", err)
	}
	before = rec.count()
	refused(t, base(strings.Replace(ok, "vs1", "vs2", 1), nil), "a changed view state")
	refused(t, base(ok+"&form1%3AtfOutro=1", nil), "a field the form does not have")
	refused(t, base(strings.Replace(ok, "&form1%3AihPesquisar_submittedField=form1%3AihPesquisar", "", 1), nil), "no click mark")
	refused(t, base(strings.Replace(ok, "tfNif=", "tfNif=1", 1), nil), "a filled field that is no filter")
	refused(t, base(ok, func(p *permit) { p.path = "/y.jsp" }), "another form's address")
	refused(t, base(ok, nil, "PUT"), "a PUT that carries a click")
	refused(t, base(ok, func(p *permit) {
		p.control = "form1:ihApagar"
		p.marker = url.Values{"form1:ihApagar_submittedField": {"form1:ihApagar"}}
	}), "a permit for a control sigod does not read with")
	if rec.count() != before {
		t.Fatalf("%d refused requests reached the server", rec.count()-before)
	}
}

func TestSIGOsRedirectKeepsTheClickButOnlyAtSIGO(t *testing.T) {
	c, rec, p := testClient(t)
	ctx := context.Background()
	form1 := p.Form("form1")
	_, search, _ := p.Find("form1:ihPesquisar")
	loop := *form1
	loop.Action = strings.Replace(form1.Action, "/areareservada/faces/x.jsp", "/loop.jsp", 1)
	before := rec.count()
	_, err := c.click(ctx, &loop, search, nil, nil)
	refused(t, err, "a redirect that goes round")
	if n := rec.hits["POST /loop.jsp"]; n != 1 {
		t.Errorf("the looping click reached /loop.jsp %d times, want once", n)
	}
	// A GET changes nothing, and SIGO answers a search with a redirect to a GET of the same page; a GET loop
	// ends after five redirects.
	if _, err := c.hc.Get(c.base.ResolveReference(&url.URL{Path: "/loop.jsp"}).String()); err == nil {
		t.Error("a GET loop did not end")
	}
	away := *form1
	away.Action = strings.Replace(form1.Action, "/areareservada/faces/x.jsp", "/away.jsp", 1)
	_, err = c.click(ctx, &away, search, nil, nil)
	refused(t, err, "a redirect away from SIGO")
	if rec.count() != before {
		t.Fatal("a redirected click was answered")
	}
	if _, err := c.click(ctx, form1, search, nil, nil); err != nil || !strings.HasPrefix(rec.seen[len(rec.seen)-1], "POST /x.jsp") {
		t.Fatalf("SIGO's own redirect: %v", err)
	}
}

func TestAFileLeavesOnlyAsTheImportAPersonConfirmed(t *testing.T) {
	c, rec, p := testClient(t)
	ctx := context.Background()
	fx := p.Form("form_excel")
	_, gravar, _ := p.Find("form_excel:ihUpload")
	before := rec.count()
	_, err := c.send(ctx, fx, gravar, nil, nil)
	refused(t, err, "Gravar without a file")
	if rec.count() != before {
		t.Fatal("Gravar without a file reached the server")
	}
	if _, err := c.send(ctx, fx, gravar, nil, &attachment{"form_excel:fileUploadExcel", "m.xlsx", []byte("PK file"), sha256.Sum256([]byte("PK changed"))}); !errors.Is(err, ErrRefused) {
		t.Fatalf("a file whose bytes are not the ones confirmed: %v", err)
	}
	if rec.count() != before {
		t.Fatal("a changed file reached the server")
	}
	tpl := Control{ID: template, Kind: "link"}
	fx.Controls = append(fx.Controls, tpl)
	if _, err := c.send(ctx, fx, tpl, nil, &attachment{"form_excel:fileUploadExcel", "m.xlsx", []byte("PK file"), sha256.Sum256([]byte("PK file"))}); !errors.Is(err, ErrRefused) {
		t.Fatalf("a confirmed file with a read click: %v", err)
	}
	if rec.count() != before {
		t.Fatal("a file went out with a read click")
	}
	if _, err := c.send(ctx, fx, gravar, nil, &attachment{"form_excel:fileUploadExcel", "m.xlsx", []byte("PK file"), sha256.Sum256([]byte("PK file"))}); err != nil {
		t.Fatalf("the confirmed import: %v", err)
	}
	if last := rec.seen[len(rec.seen)-1]; !strings.Contains(last, "PK file") || !strings.HasPrefix(last, "POST /x.jsp") {
		t.Fatalf("the import reached the server as %q", last)
	}

	// A body whose file is not the one confirmed.
	before = rec.count()
	var body bytes.Buffer
	body.WriteString("--b\r\nContent-Disposition: form-data; name=\"com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer\"\r\n\r\nform_excel:ihUpload\r\n" +
		"--b\r\nContent-Disposition: form-data; name=\"form_excel:fileUploadExcel\"; filename=\"m.xlsx\"\r\n\r\nanother file\r\n--b--\r\n")
	pm := &permit{path: "/areareservada/faces/x.jsp", control: write,
		marker:   url.Values{commandField: {write}},
		rendered: url.Values{}, types: map[string]string{"form_excel:fileUploadExcel": "file"}, filters: map[string]bool{},
		file: &upload{"form_excel:fileUploadExcel", sha256.Sum256([]byte("PK file"))}}
	req, _ := http.NewRequestWithContext(context.WithValue(ctx, permitKey{}, pm), "POST", fx.Action, bytes.NewReader(body.Bytes()))
	req.Header.Set("Content-Type", "multipart/form-data; boundary=b")
	_, err = c.hc.Do(req)
	refused(t, err, "a file other than the confirmed one")
	if rec.count() != before {
		t.Fatal("an unconfirmed file reached the server")
	}
}
