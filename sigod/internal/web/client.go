// Package web is sigod's SIGO client. SIGO (www.sigo.pt) is a JSF 1 application built with Sun's Woodstock
// components: every screen opens by posting a form back, never by a plain link. The client signs in as a
// person does, clicks the way SIGO's own scripts click, and reads the HTML that comes back. Its transport,
// the guard, keeps anything else from reaching SIGO.
package web

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net"
	"net/http"
	"net/http/cookiejar"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
)

// UserAgent names sigod to SIGO.
const UserAgent = "sigod (+https://github.com/septagon-oss/sigo)"

// ErrSignIn is the error when SIGO does not sign the account in.
var ErrSignIn = errors.New("SIGO did not sign in")

// Screens are the screens sigod opens, by their names in SIGO's menu, with the menu link that opens each.
var Screens = map[string]string{
	"Módulos":                "LINK910",
	"Cursos":                 "LINK920",
	"Ações de Formação":      "LINK570",
	"Formandos e Inscrições": "LINK590",
	"Gestão de Inscrições":   "LINK600",
}

// Searches are, for each screen, the control that runs its search and the table the search fills.
var Searches = map[string]struct{ Control, Table string }{
	"Módulos":                {"form1:ihPesquisar", "form1:table1:tableRowGroup1"},
	"Cursos":                 {"form1:ihPesquisar", "form1:table1:tableRowGroup1"},
	"Ações de Formação":      {"form1:ihPesquisar", "form1:table1:tableRowGroup1"},
	"Formandos e Inscrições": {"form1:ihFiltrar", "form1:table1:tableRowGroup1"},
	"Gestão de Inscrições":   {"form1:ihPesquisar", "form1:table1:tableRowGroup1"},
}

// Client is a SIGO session for one entity's account. Its calls take turns: SIGO's screens hold one person's
// place, and two at once would step on each other.
type Client struct {
	base           *url.URL
	user, password string
	hc             *http.Client
	log            *slog.Logger

	mu    sync.Mutex
	page  *Page // the screen SIGO shows now; nil before signing in
	cutAt int   // how many actions SIGO showed when it last said it shows only some
}

// New returns a client for SIGO at base, such as https://www.sigo.pt, that signs in with the account's user
// and password when it first needs to. Only https is accepted, but for a SIGO on this machine (the fake).
func New(base, user, password string, log *slog.Logger) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil {
		return nil, err
	}
	host := u.Hostname()
	if u.Scheme != "https" && !(u.Scheme == "http" && (host == "localhost" || net.ParseIP(host).IsLoopback())) {
		return nil, fmt.Errorf("SIGO's address must be https: %s", u.Redacted())
	}
	if user == "" || password == "" {
		return nil, errors.New("SIGO's user and password are both needed")
	}
	if log == nil {
		log = slog.New(slog.DiscardHandler)
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	c := &Client{base: u, user: user, password: password, log: log}
	c.hc = &http.Client{
		Jar:       jar,
		Timeout:   2 * time.Minute,
		Transport: &guard{base: u, next: http.DefaultTransport.(*http.Transport).Clone(), log: log},
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) > 5 {
				return errors.New("SIGO redirected more than five times")
			}
			return nil
		},
	}
	return c, nil
}

// Open shows a screen from SIGO's menu, signing in first, and again if SIGO's session has ended.
func (c *Client) Open(ctx context.Context, screen string) (*Page, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.open(ctx, screen)
}

// Result is a search's answer: its table's columns, the rows of all its pages, and what SIGO said.
type Result struct {
	Columns []Column
	Rows    [][]string
	// Message is what SIGO said about this search. SIGO keeps its last message for the whole session and
	// shows it on every screen until another replaces it, so a message already showing before the search is
	// not reported.
	Message string
	// Partial is whether SIGO may not have shown every result: it said so (only Ações de Formação does), or
	// the pages did not end.
	Partial bool
}

// maxPages bounds how many pages of results sigod reads for one search.
const maxPages = 100

// cut is how SIGO says it shows only some of the results.
const cut = "Não estão visiveis todos os resultados"

// next is the link to a result's next page; on the last page SIGO shows it disabled, not as a link.
const next = "form1:table1:_tableActionsBottom:_paginationNextButton"

// Search opens a screen, fills its search's filters (SIGO's field name → value), runs the search and reads
// every page of the table it fills.
func (c *Client) Search(ctx context.Context, screen string, filters map[string]string) (Result, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	s, ok := Searches[screen]
	if !ok {
		return Result{}, fmt.Errorf("sigod does not search %q", screen)
	}
	p, err := c.open(ctx, screen)
	if err != nil {
		return Result{}, err
	}
	before := p.Message
	f, ctl, ok := p.Find(s.Control)
	if !ok {
		return Result{}, fmt.Errorf("SIGO's %s has no %s", screen, s.Control)
	}
	for name := range filters {
		if _, ok := f.Field(name); !ok {
			return Result{}, fmt.Errorf("SIGO's %s has no field %s", screen, name)
		}
	}
	if p, err = c.click(ctx, f, ctl, filters, nil); err != nil {
		return Result{}, err
	}
	c.page = p
	t := p.Table(s.Table)
	if t == nil {
		return Result{}, fmt.Errorf("SIGO's %s shows no table %s", screen, s.Table)
	}
	r := Result{Columns: t.Columns, Rows: t.Rows}
	if p.Message != before {
		r.Message = p.Message
	}
	cutNow, cutNew := screen == "Ações de Formação" && strings.Contains(p.Message, cut), p.Message != before
	for page := 2; ; page++ {
		f, ctl, ok := p.Find(next)
		if !ok {
			break
		}
		if page > maxPages {
			r.Partial = true
			break
		}
		if p, err = c.click(ctx, f, ctl, nil, nil); err != nil {
			return Result{}, err
		}
		c.page = p
		t := p.Table(s.Table)
		if t == nil || len(t.Rows) == 0 || (len(r.Rows) >= len(t.Rows) && slices.EqualFunc(r.Rows[len(r.Rows)-len(t.Rows):], t.Rows, slices.Equal)) {
			r.Partial = true // a page that did not move on
			break
		}
		r.Rows = append(r.Rows, t.Rows...)
	}
	// SIGO's cut message stays on after the search that caused it. sigod's session starts without one, so
	// it saw that search, and how many results SIGO stopped at: a later result with fewer was not cut.
	if cutNow {
		if cutNew || c.cutAt == 0 {
			c.cutAt = len(r.Rows)
			r.Partial = true
		} else if len(r.Rows) >= c.cutAt {
			r.Partial = true
		}
	}
	return r, nil
}

// Answer is what SIGO shows after an import: its message if it shows a new one, a file if it sends one
// (such as a list of the rows it refused), and whether it asks a question, which sigod never answers.
type Answer struct {
	Message  string
	Question bool
	File     []byte
	FileName string
}

// Import sends an import file through the screen's import box, as a person does by choosing the file and
// clicking Gravar, and returns SIGO's answer. It is the one change sigod makes in SIGO: sigod's API calls it
// only for an import a person confirmed, and confirmed is the SHA-256 of the file that person saw. The file
// leaves only if its bytes have that sum.
//
// SIGO took the file only if it shows the import screen again. Any other answer, such as its sign-in page
// when its session ended, is an error, as sigod cannot tell whether SIGO took the file: a person looks.
func (c *Client) Import(ctx context.Context, screen, filename string, data []byte, confirmed [sha256.Size]byte) (Answer, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.open(ctx, screen)
	if err != nil {
		return Answer{}, err
	}
	f, ctl, ok := p.Find(write)
	if !ok {
		return Answer{}, fmt.Errorf("SIGO's %s has no import box", screen)
	}
	field := ""
	for _, x := range f.Fields {
		if x.Type == "file" {
			field = x.Name
		}
	}
	if field == "" {
		return Answer{}, fmt.Errorf("SIGO's %s import box has no file field", screen)
	}
	before := p.Message
	res, err := c.send(ctx, f, ctl, nil, &attachment{field, filename, data, confirmed})
	if err != nil {
		return Answer{}, err
	}
	if res.page == nil {
		return Answer{File: res.file, FileName: res.name}, nil
	}
	c.page = res.page
	if _, _, ok := res.page.Find(write); !ok {
		return Answer{}, fmt.Errorf("after Gravar, SIGO did not show %s's import box again (its session may have ended), so sigod cannot tell whether it took the file: look in SIGO", screen)
	}
	a := Answer{Question: res.page.Question}
	if res.page.Message != before {
		a.Message = res.page.Message
	}
	return a, nil
}

// Current returns the screen SIGO shows now, or nil before signing in.
func (c *Client) Current() *Page {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.page
}

// Template downloads the template of a screen's import box, in its XLSX form, as a person does with the
// link "formato XLSX".
func (c *Client) Template(ctx context.Context, screen string) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	p, err := c.open(ctx, screen)
	if err != nil {
		return nil, err
	}
	f, ctl, ok := p.Find(template)
	if !ok {
		return nil, fmt.Errorf("SIGO's %s has no XLSX template", screen)
	}
	res, err := c.send(ctx, f, ctl, nil, nil)
	if err != nil {
		return nil, err
	}
	if res.page != nil {
		c.page = res.page
		return nil, fmt.Errorf("SIGO's %s answered a page, not its template", screen)
	}
	return res.file, nil
}

// SignOut ends SIGO's session, when there is one.
func (c *Client) SignOut(ctx context.Context) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.page == nil || !c.page.SignedIn() {
		return nil
	}
	f, ctl, _ := c.page.Find("Pf_header:linkSair")
	_, err := c.click(ctx, f, ctl, nil, nil)
	c.page = nil
	return err
}

func (c *Client) open(ctx context.Context, screen string) (*Page, error) {
	link, ok := Screens[screen]
	if !ok {
		return nil, fmt.Errorf("sigod does not open %q", screen)
	}
	for try := 0; try < 2; try++ {
		if c.page == nil || !c.page.SignedIn() {
			if err := c.signIn(ctx); err != nil {
				return nil, err
			}
		}
		f, ctl, ok := c.page.Find(":Pf_menu:" + link)
		if !ok {
			return nil, fmt.Errorf("SIGO's menu has no %s (%s)", screen, link)
		}
		p, err := c.click(ctx, f, ctl, nil, nil)
		if errors.Is(err, ErrRefused) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return nil, err
		}
		if err == nil && p.SignedIn() {
			c.page = p
			return p, nil
		}
		c.page = nil // SIGO's session ended, or its page state did: sign in again once
		if try == 1 && err != nil {
			return nil, err
		}
	}
	return nil, fmt.Errorf("%w: SIGO signed the account out on opening %s", ErrSignIn, screen)
}

func (c *Client) signIn(ctx context.Context) error {
	res, err := c.fetch(ctx, c.base.JoinPath("/").String())
	if err != nil {
		return err
	}
	f, ctl, ok := res.Find("form1:ihEntrar")
	if !ok {
		return fmt.Errorf("%w: no sign-in form at %s", ErrSignIn, clean(res.URL.Path))
	}
	p, err := c.click(ctx, f, ctl, map[string]string{
		"form1:tfUtilizador":       c.user,
		"form1:pfSenha":            c.password,
		"form1:hiddenFieldVersion": "sigod",
	}, nil)
	if err != nil {
		return err
	}
	if !p.SignedIn() {
		return fmt.Errorf("%w: %s", ErrSignIn, p.Message)
	}
	c.log.Info("signed in")
	c.page = p
	return nil
}

func (c *Client) fetch(ctx context.Context, u string) (*Page, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	res, err := c.do(req)
	if err != nil {
		return nil, err
	}
	if res.page == nil {
		return nil, fmt.Errorf("SIGO sent a file, not a page, at %s", clean(req.URL.Path))
	}
	return res.page, nil
}

func (c *Client) click(ctx context.Context, f *Form, ctl Control, filters map[string]string, file *attachment) (*Page, error) {
	res, err := c.send(ctx, f, ctl, filters, file)
	if err != nil {
		return nil, err
	}
	if res.page == nil {
		return nil, fmt.Errorf("SIGO sent a file, not a page, for %s", ctl.ID)
	}
	return res.page, nil
}

// attachment is the file of an import, and the SHA-256 of the file the person confirmed.
type attachment struct {
	field, name string
	data        []byte
	confirmed   [sha256.Size]byte
}

// send posts the form as a browser does when the control is clicked: its fields as SIGO rendered them,
// the filters in place of their fields' values, and the click's own mark.
func (c *Client) send(ctx context.Context, f *Form, ctl Control, filters map[string]string, file *attachment) (result, error) {
	action, err := url.Parse(f.Action)
	if err != nil {
		return result{}, err
	}
	p := &permit{path: clean(action.Path), control: ctl.ID, marker: url.Values{}, rendered: url.Values{},
		types: map[string]string{}, filters: map[string]bool{}}
	switch ctl.Kind {
	case "link":
		p.marker.Set(ctl.ID+"_submittedField", ctl.ID)
		for i := 0; i+1 < len(ctl.Params); i += 2 {
			p.marker.Add(ctl.Params[i], ctl.Params[i+1])
		}
	case "command":
		p.marker.Set(commandField, ctl.ID)
	default:
		return result{}, fmt.Errorf("sigod does not click %s %s", ctl.Kind, ctl.ID)
	}
	type kv struct{ k, v string }
	var fields []kv
	var files []string
	for _, x := range f.Fields {
		p.types[x.Name] = x.Type
		if p.marker.Has(x.Name) {
			continue
		}
		switch x.Type {
		case "file":
			files = append(files, x.Name)
			continue
		case "checkbox", "radio", "select-multiple":
			if !x.Checked {
				continue
			}
		}
		p.rendered.Add(x.Name, x.Value)
		v, ok := filters[x.Name]
		if ok {
			p.filters[x.Name] = true
		} else {
			v = x.Value
		}
		fields = append(fields, kv{x.Name, v})
	}
	for k, vs := range p.marker {
		for _, v := range vs {
			fields = append(fields, kv{k, v})
		}
	}
	var body bytes.Buffer
	contentType := "application/x-www-form-urlencoded"
	if f.multipart() {
		mw := multipart.NewWriter(&body)
		for _, x := range fields {
			if err := mw.WriteField(x.k, x.v); err != nil {
				return result{}, err
			}
		}
		for _, name := range files {
			filename, data := "", []byte(nil)
			if file != nil && file.field == name {
				filename, data = file.name, file.data
				p.file = &upload{name, file.confirmed}
			}
			h := textproto.MIMEHeader{}
			h.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": name, "filename": filename}))
			h.Set("Content-Type", "application/octet-stream")
			w, err := mw.CreatePart(h)
			if err != nil {
				return result{}, err
			}
			w.Write(data)
		}
		mw.Close()
		contentType = mw.FormDataContentType()
	} else {
		if file != nil {
			return result{}, errors.New("a file in a form that takes none")
		}
		v := url.Values{}
		for _, x := range fields {
			v.Add(x.k, x.v)
		}
		body.WriteString(v.Encode())
	}
	if file != nil && p.file == nil {
		return result{}, fmt.Errorf("the form has no file field %s", file.field)
	}
	req, err := http.NewRequestWithContext(context.WithValue(ctx, permitKey{}, p), http.MethodPost, f.Action, bytes.NewReader(body.Bytes()))
	if err != nil {
		return result{}, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Origin", c.base.Scheme+"://"+c.base.Host)
	if c.page != nil && c.page.URL != nil {
		req.Header.Set("Referer", c.page.URL.String())
	}
	return c.do(req)
}

type result struct {
	page *Page
	file []byte
	name string
}

func (c *Client) do(req *http.Request) (result, error) {
	req.Header.Set("User-Agent", UserAgent)
	resp, err := c.hc.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			ue.URL = cleanURL(ue.URL)
		}
		return result{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return result{}, fmt.Errorf("SIGO answered %s at %s", resp.Status, clean(resp.Request.URL.Path))
	}
	body := io.LimitReader(resp.Body, 32<<20)
	mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
	if mt != "text/html" {
		b, err := io.ReadAll(body)
		_, dp, _ := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
		return result{file: b, name: dp["filename"]}, err
	}
	p, err := Parse(body, resp.Request.URL)
	return result{page: p}, err
}

func cleanURL(s string) string {
	u, err := url.Parse(s)
	if err != nil {
		return "(an address)"
	}
	u.Path, u.RawPath, u.RawQuery = clean(u.Path), "", ""
	return u.String()
}
