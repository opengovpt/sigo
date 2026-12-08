// Package fake is a pretend SIGO, for sigod's tests and for trying sigod without a SIGO account. It serves
// the screens recorded in screens/ (their shapes: forms, fields, controls and table columns, and none of
// SIGO's data), answers clicks the way SIGO does, shows the synthetic rows it is given, and records every
// click and import it receives.
package fake

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"

	"github.com/opengovpt/sigo"
	"github.com/opengovpt/sigo/internal/xlsx"
	"github.com/opengovpt/sigo/sigod/internal/web"
)

//go:embed screens/*.json
var files embed.FS

// Shapes returns the recorded screens, by screen name.
func Shapes() (map[string]web.Shape, error) {
	entries, err := files.ReadDir("screens")
	if err != nil {
		return nil, err
	}
	out := map[string]web.Shape{}
	for _, e := range entries {
		b, err := files.ReadFile("screens/" + e.Name())
		if err != nil {
			return nil, err
		}
		var s web.Shape
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, fmt.Errorf("%s: %w", e.Name(), err)
		}
		if e.Name() != s.File() {
			return nil, fmt.Errorf("%s records %s, so it must be named %s", e.Name(), s.Screen, s.File())
		}
		out[s.Screen] = s
	}
	return out, nil
}

// Click is a click the fake received: the control and the names of the fields it carried.
type Click struct {
	Screen, Control string
	Fields          []string
}

// Import is an import file the fake received through a screen's Gravar.
type Import struct {
	Screen, FileName string
	Data             []byte
}

// SIGO is the pretend SIGO. Its zero value is not usable: call New.
type SIGO struct {
	user, password string
	// More are other accounts SIGO takes, each user's password.
	More map[string]string
	// Rows are, per screen, the rows its search shows: a cell per column of its table.
	Rows map[string][][]string

	// PageSize is how many rows a page of results shows (SIGO: 11 for modules and courses).
	PageSize int
	// Cut is how many results Ações de Formação shows at most before it says not all are visible
	// (SIGO showed 110); 0 for no cut.
	Cut int

	mu       sync.Mutex
	shapes   map[string]web.Shape
	byPath   map[string]string
	sessions map[string]*session
	clicks   []Click
	imports  []Import
}

// session is what SIGO keeps for one person: whether signed in, its last message, which it shows on every
// screen until another replaces it, and the last search's results and page.
type session struct {
	message string
	screen  string // the screen of the last search
	rows    [][]string
	page    int
}

// New returns a pretend SIGO that signs in user with password.
func New(user, password string) (*SIGO, error) {
	shapes, err := Shapes()
	if err != nil {
		return nil, err
	}
	s := &SIGO{user: user, password: password, Rows: map[string][][]string{}, PageSize: 11, Cut: 110,
		shapes: shapes, byPath: map[string]string{}, sessions: map[string]*session{}}
	for name, sh := range shapes {
		s.byPath[sh.Path] = name
	}
	return s, nil
}

// Clicks returns the clicks received so far.
func (s *SIGO) Clicks() []Click {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Click(nil), s.clicks...)
}

// Imports returns the import files received so far.
func (s *SIGO) Imports() []Import {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Import(nil), s.imports...)
}

// EndSessions signs everyone out, as SIGO does when a session times out.
func (s *SIGO) EndSessions() {
	s.mu.Lock()
	defer s.mu.Unlock()
	clear(s.sessions)
}

var menuLink = regexp.MustCompile(`:Pf_menu:(LINK\d+)$`)

func (s *SIGO) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	if i := strings.Index(path, ";"); i >= 0 {
		path = path[:i]
	}
	// SIGO sends its reserved area's addresses on with the same method and body.
	for _, prefix := range []string{"/areareservada", "/faces"} {
		if strings.HasPrefix(path, prefix+"/") {
			http.Redirect(w, r, strings.TrimPrefix(path, prefix), http.StatusTemporaryRedirect)
			return
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	key := ""
	if c, err := r.Cookie("JSESSIONID"); err == nil && c.Value != "" {
		key = c.Value
	} else {
		b := make([]byte, 12)
		rand.Read(b)
		key = hex.EncodeToString(b)
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: key, Path: "/", HttpOnly: true})
	}
	if path == "/" {
		http.Redirect(w, r, "/Login.jsp", http.StatusFound)
		return
	}
	screen, ok := s.byPath[path]
	if !ok {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet {
		if screen != "Login" && s.sessions[key] == nil {
			http.Redirect(w, r, "/Login.jsp", http.StatusFound)
			return
		}
		msg, table := "", (*session)(nil)
		if ses := s.sessions[key]; ses != nil {
			msg = ses.message
			if ses.rows != nil && ses.screen == screen {
				table = ses
			}
		}
		s.render(w, key, screen, msg, table)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "method", http.StatusMethodNotAllowed)
		return
	}
	values, file, err := form(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	control := ""
	for name, vs := range values {
		if strings.HasSuffix(name, "_submittedField") && len(vs) == 1 && vs[0] == strings.TrimSuffix(name, "_submittedField") {
			control = vs[0]
		}
	}
	if v := values.Get("com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer"); v != "" {
		control = v
	}
	click := Click{Screen: screen, Control: control}
	for name := range values {
		click.Fields = append(click.Fields, name)
	}
	s.clicks = append(s.clicks, click)
	if screen == "Login" {
		user, password := values.Get("form1:tfUtilizador"), values.Get("form1:pfSenha")
		if more, ok := s.More[user]; control == "form1:ihEntrar" && ((user == s.user && password == s.password) || (ok && password == more)) {
			s.sessions[key] = &session{}
			http.Redirect(w, r, "/areareservada/faces/Inicio.jsp", http.StatusFound)
			return
		}
		s.render(w, key, "Login", "Utilizador ou senha inválidos.", nil)
		return
	}
	ses := s.sessions[key]
	if ses == nil {
		http.Redirect(w, r, "/Login.jsp", http.StatusFound)
		return
	}
	// JSF refuses a post whose form came back without its view state.
	sent := ""
	for _, f := range s.shapes[screen].Forms {
		if values.Get(f.ID+"_hidden") == f.ID+"_hidden" {
			sent = f.ID
		}
	}
	if sent == "" || values.Get("javax.faces.ViewState") != viewState(sent) {
		http.Error(w, "javax.faces.application.ViewExpiredException", http.StatusInternalServerError)
		return
	}
	switch {
	case strings.HasSuffix(control, "Pf_header:linkSair"):
		delete(s.sessions, key)
		http.Redirect(w, r, "/Login.jsp", http.StatusFound)
	case menuLink.MatchString(control):
		link := menuLink.FindStringSubmatch(control)[1]
		for name, sc := range web.Screens {
			if sc.Link == link {
				s.render(w, key, name, ses.message, nil)
				return
			}
		}
		s.render(w, key, "Inicio", ses.message, nil)
	case control == web.Screens[screen].Search:
		var filters []string
		for _, f := range s.shapes[screen].Forms {
			for _, x := range f.Fields {
				if typ, name, _ := strings.Cut(x, " "); typ == "text" && values.Get(name) != "" {
					filters = append(filters, strings.ToLower(values.Get(name)))
				}
			}
		}
		ses.rows, ses.page, ses.screen = [][]string{}, 0, screen
		for _, row := range s.Rows[screen] {
			if all(filters, func(f string) bool { return strings.Contains(strings.ToLower(strings.Join(row, "\x00")), f) }) {
				ses.rows = append(ses.rows, row)
			}
		}
		if len(ses.rows) == 0 {
			ses.message = "A pesquisa efectuada não obteve registos."
		}
		if screen == "Ações de Formação" && s.Cut > 0 && len(ses.rows) > s.Cut {
			ses.rows = ses.rows[:s.Cut]
			ses.message = "Não estão visiveis todos os resultados. Se não encontrar a Ação, redefina os critérios de pesquisa."
		}
		// SIGO answers a search with a redirect, and shows the result on the GET that follows.
		http.Redirect(w, r, r.URL.Path, http.StatusFound)
	case control == "form1:table1:_tableActionsBottom:_paginationNextButton" && ses.rows != nil:
		ses.page++
		s.render(w, key, screen, ses.message, ses)
	case control == "form_excel:DownloadTemplateFileXLSX" && file == nil:
		var sheets []xlsx.Sheet
		for _, sh := range sigo.Templates()[screen] {
			sheets = append(sheets, xlsx.Sheet{Name: sh.Name, Rows: [][]string{sh.Header}})
		}
		sheets = append(sheets, xlsx.Sheet{Name: "Listas", Rows: [][]string{{"Listas"}}})
		w.Header().Set("Content-Type", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet")
		w.Header().Set("Content-Disposition", `attachment; filename="Template.xlsx"`)
		xlsx.Write(w, sheets...)
	case control == "form_excel:ihUpload" && file != nil:
		s.imports = append(s.imports, Import{screen, file.name, file.data})
		ses.message = "Ficheiro importado."
		s.render(w, key, screen, ses.message, nil)
	default:
		s.render(w, key, screen, ses.message, nil)
	}
}

func all(list []string, ok func(string) bool) bool {
	for _, x := range list {
		if !ok(x) {
			return false
		}
	}
	return true
}

type upload struct {
	name string
	data []byte
}

func form(r *http.Request) (url.Values, *upload, error) {
	mt, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return nil, nil, err
	}
	if mt != "multipart/form-data" {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, nil, err
		}
		v, err := url.ParseQuery(string(b))
		return v, nil, err
	}
	v := url.Values{}
	var file *upload
	mr := multipart.NewReader(r.Body, params["boundary"])
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return v, file, nil
		}
		if err != nil {
			return nil, nil, err
		}
		b, err := io.ReadAll(p)
		if err != nil {
			return nil, nil, err
		}
		_, dp, _ := mime.ParseMediaType(p.Header.Get("Content-Disposition"))
		if name, isFile := dp["filename"]; !isFile {
			v.Add(dp["name"], string(b))
		} else if name != "" {
			file = &upload{name, b}
		}
	}
}

func viewState(form string) string { return "fake-view-state-" + form }

type field struct{ Type, Name, Value string }

type control struct{ Kind, ID string }

type formView struct {
	ID, Action, Enctype string
	Fields              []field
	Controls            []control
}

type tableView struct {
	ID      string
	Columns []web.Column
	Rows    [][]string
	First   int  // the first row's index: SIGO counts rows from the first result, not from the page
	Next    bool // whether there is a next page
}

var page = template.Must(template.New("page").Funcs(template.FuncMap{"add": func(a, b int) int { return a + b }}).Parse(`<!doctype html>
<html lang="pt"><head><meta charset="utf-8"><title>SIGO</title></head><body>
<div id="Pf_tituloMsg:gridConfirmacao" class="hidden"></div>
<span id="Pf_tituloMsg:stMsg">{{.Message}}</span>
{{range .Forms}}<form id="{{.ID}}" method="post" action="{{.Action}}" enctype="{{.Enctype}}">
{{$form := .ID}}{{range .Fields}}{{if eq .Type "select"}}<select name="{{.Name}}"><option value="">Todos</option></select>
{{else if eq .Type "textarea"}}<textarea name="{{.Name}}"></textarea>
{{else}}<input type="{{.Type}}" name="{{.Name}}" value="{{.Value}}">
{{end}}{{end}}{{range .Controls}}{{if eq .Kind "link"}}<a id="{{.ID}}" href="#" onclick="return hyperlink_submit(this, '{{$form}}', null);">{{.ID}}</a>
{{else if eq .Kind "command"}}<a id="{{.ID}}" href="#" onclick="document.forms['{{$form}}']['com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer'].value='{{.ID}}';document.forms['{{$form}}'].submit(); return false;">{{.ID}}</a>
{{else}}<input type="submit" name="{{.ID}}" value="">
{{end}}{{end}}</form>
{{end}}{{range .Tables}}{{$t := .}}<table id="{{.ID}}"><tr>{{range .Columns}}<th id="{{$t.ID}}:{{.ID}}:_columnHeader">{{.Header}}</th>{{end}}</tr>
{{range $i, $row := .Rows}}<tr>{{range $j, $c := $t.Columns}}<td id="{{$t.ID}}:{{add $t.First $i}}:{{$c.ID}}">{{with index $row $j}}{{if eq . "true"}}<span class="CbSpnDis"><input type="checkbox" checked="checked" value="true" disabled="disabled"></span>{{else if eq . "false"}}<span class="CbSpnDis"><input type="checkbox" value="true" disabled="disabled"></span>{{else}}{{.}}{{end}}{{end}}</td>{{end}}</tr>
{{end}}</table>
{{if .Next}}<a id="form1:table1:_tableActionsBottom:_paginationNextButton" href="#" onclick="return hyperlink_submit(this, 'form1', null);">&gt;</a>
{{else if .Rows}}<span id="form1:table1:_tableActionsBottom:_paginationNextButton" class=" disabled"></span>
{{end}}
{{end}}</body></html>
`))

func (s *SIGO) render(w http.ResponseWriter, key, screen, message string, results *session) {
	sh := s.shapes[screen]
	data := struct {
		Message string
		Forms   []formView
		Tables  []tableView
	}{Message: message}
	for _, f := range sh.Forms {
		v := formView{ID: f.ID, Action: f.Path + ";jsessionid=" + key, Enctype: "application/x-www-form-urlencoded"}
		if f.Multipart {
			v.Enctype = "multipart/form-data"
		}
		for _, x := range f.Fields {
			typ, name, _ := strings.Cut(x, " ")
			if strings.Contains(name, ":#:") {
				continue
			}
			value := ""
			switch {
			case name == "javax.faces.ViewState":
				value = viewState(f.ID)
			case name == f.ID+"_hidden":
				value = name
			case typ == "select-multiple":
				continue
			}
			v.Fields = append(v.Fields, field{typ, name, value})
		}
		for _, c := range f.Controls {
			kind, id, _ := strings.Cut(c, " ")
			if !strings.Contains(id, ":#:") {
				v.Controls = append(v.Controls, control{kind, id})
			}
		}
		data.Forms = append(data.Forms, v)
	}
	for _, t := range sh.Tables {
		tv := tableView{ID: t.ID, Columns: t.Columns}
		if results != nil && t.ID == web.Results {
			from := min(results.page*s.PageSize, len(results.rows))
			to := min(from+s.PageSize, len(results.rows))
			tv.First = from
			for _, r := range results.rows[from:to] {
				tv.Rows = append(tv.Rows, append(r, make([]string, max(0, len(t.Columns)-len(r)))...)[:len(t.Columns)])
			}
			tv.Next = to < len(results.rows)
		}
		data.Tables = append(data.Tables, tv)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	if err := page.Execute(w, data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
