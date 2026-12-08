package web

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// Shape is what sigod relies on in a screen, and none of its data: where its forms post, their fields'
// names and types, the controls that submit them, and its tables' columns. A row's index becomes #.
// sigod check compares SIGO's screens with recorded shapes; the fake SIGO is built from the same shapes.
type Shape struct {
	Screen string       `json:"screen"`
	Path   string       `json:"path"` // the screen's own address
	Forms  []FormShape  `json:"forms"`
	Tables []TableShape `json:"tables,omitempty"`
}

// FormShape is a form's part of a Shape.
type FormShape struct {
	ID        string   `json:"id"`
	Path      string   `json:"path"`
	Multipart bool     `json:"multipart,omitempty"`
	Fields    []string `json:"fields"`   // "type name", such as "text form1:tfNif"
	Controls  []string `json:"controls"` // "kind id", such as "link form1:ihPesquisar"
}

// TableShape is a table's part of a Shape.
type TableShape struct {
	ID      string   `json:"id"`
	Columns []Column `json:"columns"`
}

// File is the name of the file that records the shape: its screen's name in lower-case ASCII, words joined by
// hyphens, such as acoes-de-formacao.json.
func (s Shape) File() string {
	return strings.ReplaceAll(strings.ToLower(ascii.Replace(s.Screen)), " ", "-") + ".json"
}

var ascii = strings.NewReplacer("á", "a", "à", "a", "â", "a", "ã", "a", "é", "e", "ê", "e", "í", "i", "ó", "o", "ô", "o", "õ", "o", "ú", "u", "ç", "c")

var rowIndex = regexp.MustCompile(`:\d+:`)

// Shape returns the page's shape, naming the screen.
func (p *Page) Shape(screen string) Shape {
	s := Shape{Screen: screen}
	if p.URL != nil {
		s.Path = clean(p.URL.Path)
	}
	// After a click SIGO shows the next screen at the address the click posted to; a screen's own address is
	// where its main form posts, without the prefix SIGO redirects away.
	if f := p.Form("form1"); f != nil {
		if u, err := url.Parse(f.Action); err == nil {
			s.Path = strings.TrimPrefix(clean(u.Path), "/areareservada/faces")
		}
	}
	for _, f := range p.Forms {
		fs := FormShape{ID: f.ID, Path: f.Action, Multipart: f.multipart()}
		if u, err := url.Parse(f.Action); err == nil {
			fs.Path = clean(u.Path)
		}
		for _, x := range f.Fields {
			fs.Fields = appendNew(fs.Fields, x.Type+" "+rowIndex.ReplaceAllString(x.Name, ":#:"))
		}
		for _, c := range f.Controls {
			fs.Controls = appendNew(fs.Controls, c.Kind+" "+rowIndex.ReplaceAllString(c.ID, ":#:"))
		}
		s.Forms = append(s.Forms, fs)
	}
	for _, t := range p.Tables {
		s.Tables = append(s.Tables, TableShape{ID: t.ID, Columns: t.Columns})
	}
	return s
}

func appendNew(list []string, v string) []string {
	if slices.Contains(list, v) {
		return list
	}
	return append(list, v)
}

// Diff lists what differs between a recorded shape and the screen's shape now: "- …" for what is gone,
// "+ …" for what is new. It is empty when they agree.
func (s Shape) Diff(now Shape) []string {
	was, is := s.lines(), now.lines()
	var out []string
	for _, l := range was {
		if !slices.Contains(is, l) {
			out = append(out, "- "+l)
		}
	}
	for _, l := range is {
		if !slices.Contains(was, l) {
			out = append(out, "+ "+l)
		}
	}
	return out
}

func (s Shape) lines() []string {
	out := []string{"path " + s.Path}
	for _, f := range s.Forms {
		k := "form " + f.ID
		out = append(out, k+" posts to "+f.Path)
		if f.Multipart {
			out = append(out, k+" takes files")
		}
		for _, x := range f.Fields {
			out = append(out, k+" field "+x)
		}
		for _, c := range f.Controls {
			out = append(out, k+" control "+c)
		}
	}
	for _, t := range s.Tables {
		for _, c := range t.Columns {
			out = append(out, "table "+t.ID+" column "+c.ID+" "+c.Header)
		}
	}
	return out
}
