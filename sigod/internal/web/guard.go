package web

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// ErrRefused is the error of a request the guard kept from SIGO.
var ErrRefused = errors.New("sigod refused to send this to SIGO")

// The guard is the client's transport, and the only way out to SIGO. A request leaves it when it is
//
//   - a GET or HEAD to SIGO, which a person's browser sends to show a page or a file; or
//   - a click this package built: a POST to the clicked form's own address, or where SIGO redirects it,
//     of a control sigod may click, carrying the form's fields exactly as SIGO rendered them except the
//     filters the click names, and no file but the import a person confirmed.
//
// Anything else fails with ErrRefused before it reaches the network. The log names the method, the path and
// the reason, never a value.
type guard struct {
	base *url.URL
	next http.RoundTripper
	log  *slog.Logger
}

// reads are the controls sigod clicks to read: signing in and out, the menu entries of the screens it
// reads, and those screens' searches.
var reads = regexp.MustCompile(`^(?:` +
	`form1:ihEntrar` + // Entrar, on the sign-in page
	`|(?:form_header|form1):Pf_header:linkSair` + // Sair
	`|(?:form_menu|form1):Pf_menu:LINK(?:570|590|600|910|920)` + // Ações de Formação, Formandos e Inscrições, Gestão de Inscrições, Módulos, Cursos
	`|form1:(?:ihPesquisar|ihFiltrar)` + // Pesquisar, Filtrar
	`|form1:table1:_tableActionsBottom:_paginationNextButton` + // a result's next page
	`|` + template + // an import box's template
	`)$`)

// template is the link to an import box's template in its XLSX form.
const template = "form_excel:DownloadTemplateFileXLSX"

// write is the one control sigod clicks to change SIGO: Gravar, in a screen's import box, which sends the
// import file. The guard lets it through only with the file a person confirmed.
const write = "form_excel:ihUpload"

// A permit is the click the client built: the guard checks the request against it.
type permit struct {
	path     string     // the form's address, without the session key
	control  string     // the clicked control
	marker   url.Values // what the click adds to the form: hyperlink_submit's field, the command link's, or the button
	rendered url.Values // the form's fields as SIGO rendered them, which a browser sends unchanged
	types    map[string]string
	filters  map[string]bool // the fields this click fills, such as a search's
	file     *upload         // the confirmed import, for the write
}

type upload struct {
	field string
	sum   [sha256.Size]byte
}

type permitKey struct{}

func (g *guard) RoundTrip(r *http.Request) (*http.Response, error) {
	if err := g.check(r); err != nil {
		g.log.Warn("refused", "method", r.Method, "path", clean(r.URL.Path), "why", err.Error())
		return nil, fmt.Errorf("%w: %v", ErrRefused, err)
	}
	g.log.Debug("sent", "method", r.Method, "path", clean(r.URL.Path))
	return g.next.RoundTrip(r)
}

func (g *guard) check(r *http.Request) error {
	if r.URL.Scheme != g.base.Scheme || r.URL.Host != g.base.Host {
		return errors.New("not SIGO")
	}
	p, _ := r.Context().Value(permitKey{}).(*permit)
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		if r.Body != nil && r.Body != http.NoBody {
			return errors.New("a " + r.Method + " with a body")
		}
		return nil
	}
	if r.Method != http.MethodPost || p == nil {
		return errors.New("a " + r.Method + " that is not a click")
	}
	if !p.from(r) {
		return errors.New("not the address of the clicked form")
	}
	if p.control == write {
		if p.file == nil {
			return errors.New("Gravar without a confirmed import")
		}
	} else if !reads.MatchString(p.control) {
		return fmt.Errorf("%s is not a control sigod reads with", p.control)
	}
	if r.GetBody == nil {
		return errors.New("a body the guard cannot read")
	}
	body, err := r.GetBody()
	if err != nil {
		return err
	}
	b, err := io.ReadAll(body)
	if err != nil {
		return err
	}
	return p.allows(r.Header.Get("Content-Type"), b)
}

// from reports whether the request goes to the form's address, or is SIGO's redirect of that one request
// (SIGO sends /areareservada/faces/x.jsp on to /faces/x.jsp and then /x.jsp, with the same body): at most
// three 307 or 308 hops, never back to an address the click went to, so it cannot be sent twice.
func (p *permit) from(r *http.Request) bool {
	seen := map[string]bool{}
	for hops := 0; hops <= 3; hops++ {
		path := clean(r.URL.Path)
		if seen[path] {
			return false
		}
		seen[path] = true
		if r.Response == nil {
			return path == p.path
		}
		if c := r.Response.StatusCode; c != http.StatusTemporaryRedirect && c != http.StatusPermanentRedirect {
			return false
		}
		r = r.Response.Request
	}
	return false
}

// allows checks a body against the permit.
func (p *permit) allows(contentType string, b []byte) error {
	values, files, err := parseBody(contentType, b)
	if err != nil {
		return err
	}
	for name, vs := range p.marker {
		if !slices.Equal(values[name], vs) {
			return errors.New("the click's own field is missing")
		}
	}
	for name, vs := range values {
		switch {
		case p.marker.Has(name):
		case p.filters[name]:
			switch t := p.types[name]; {
			case t == "text" || t == "select":
			case t == "password" && p.control == "form1:ihEntrar":
			default:
				return fmt.Errorf("%s is a %s field, not a filter", name, t)
			}
		case !slices.Equal(vs, p.rendered[name]):
			if !p.rendered.Has(name) {
				return fmt.Errorf("%s is not a field of the form", name)
			}
			return fmt.Errorf("%s differs from what SIGO rendered", name)
		}
	}
	for _, f := range files {
		switch {
		case f.filename == "" && len(f.data) == 0 && p.types[f.field] == "file":
		case p.control == write && p.file != nil && f.field == p.file.field && sha256.Sum256(f.data) == p.file.sum:
		default:
			return fmt.Errorf("a file in %s that no person confirmed", f.field)
		}
	}
	return nil
}

type filePart struct {
	field, filename string
	data            []byte
}

func parseBody(contentType string, b []byte) (url.Values, []filePart, error) {
	mt, params, err := mime.ParseMediaType(contentType)
	if err != nil {
		return nil, nil, err
	}
	switch mt {
	case "application/x-www-form-urlencoded":
		v, err := url.ParseQuery(string(b))
		return v, nil, err
	case "multipart/form-data":
		values := url.Values{}
		var files []filePart
		mr := multipart.NewReader(bytes.NewReader(b), params["boundary"])
		for {
			part, err := mr.NextRawPart()
			if err == io.EOF {
				return values, files, nil
			}
			if err != nil {
				return nil, nil, err
			}
			data, err := io.ReadAll(part)
			if err != nil {
				return nil, nil, err
			}
			_, dp, err := mime.ParseMediaType(part.Header.Get("Content-Disposition"))
			if err != nil {
				return nil, nil, err
			}
			if filename, isFile := dp["filename"]; isFile {
				files = append(files, filePart{dp["name"], filename, data})
			} else {
				values.Add(dp["name"], string(data))
			}
		}
	}
	return nil, nil, fmt.Errorf("a %s body", mt)
}

// clean is a path without SIGO's session key, which SIGO puts in addresses as ;jsessionid=….
func clean(path string) string {
	if i := strings.Index(strings.ToLower(path), ";jsessionid="); i >= 0 {
		return path[:i]
	}
	return path
}
