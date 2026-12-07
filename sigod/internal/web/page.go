package web

import (
	"io"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// Page is one SIGO screen as the client read it.
type Page struct {
	URL     *url.URL
	Title   string
	Forms   []*Form
	Tables  []*Table
	Message string // the text of SIGO's message line (…Pf_tituloMsg:stMsg), when it shows one
	// Question is whether SIGO shows its question box (…Pf_tituloMsg:gridConfirmacao, with Sim and Não).
	Question bool
}

// Form is a form of the page: its fields as SIGO rendered them, and the controls that submit it.
type Form struct {
	ID, Action, Enctype string
	Fields              []Field
	Controls            []Control
}

// Field is a named input, select or textarea.
type Field struct {
	Name    string
	Type    string // the input's type, or "select" or "textarea"
	Value   string // the value a browser would send; for a select, the selected option's
	Checked bool   // for a checkbox or a radio button
	Options []Option
}

// Option is one option of a select.
type Option struct{ Value, Text string }

// Control is something a person clicks to submit a form.
type Control struct {
	ID     string
	Kind   string   // "link" (Woodstock's hyperlink_submit), "command" (a Rave command link) or "submit"
	Params []string // the name, value pairs hyperlink_submit adds
}

// Table is one row group of a Woodstock table: its columns and the rows the page shows.
type Table struct {
	ID      string // such as form1:table1:tableRowGroup1
	Columns []Column
	Rows    [][]string // a cell per column, in the columns' order
}

// Column is a table column: its component id (the last part of its cells' ids) and its header.
type Column struct{ ID, Header string }

var (
	hyperlinkSubmit = regexp.MustCompile(`hyperlink_submit\(\s*this\s*,\s*'([^']+)'\s*,\s*(null|new Array\(([^)]*)\)|\[([^\]]*)\])\s*\)`)
	commandLink     = regexp.MustCompile(`document\.forms\['([^']+)'\]\['com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer'\]\.value\s*=\s*'([^']+)'`)
	quoted          = regexp.MustCompile(`'((?:[^'\\]|\\.)*)'`)
	cellID          = regexp.MustCompile(`^(.+):(\d+):([^:]+)(?::.*)?$`)
)

// commandField is where a Rave command link writes its own id before submitting its form.
const commandField = "com_sun_rave_web_ui_appbase_renderer_CommandLinkRendererer"

// Parse reads a SIGO page.
func Parse(r io.Reader, at *url.URL) (*Page, error) {
	root, err := html.Parse(r)
	if err != nil {
		return nil, err
	}
	p := &Page{URL: at}
	forms := map[string]*Form{}
	type pending struct {
		form string
		c    Control
	}
	var later []pending
	tables := map[string]*Table{}
	type cell struct {
		group string
		row   int
		col   string
	}
	cells := map[cell]string{}
	var order []string // table groups in the order their headers appear
	var cur *Form
	var walk func(n *html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			id := attr(n, "id")
			switch n.Data {
			case "title":
				p.Title = text(n)
			case "form":
				cur = &Form{ID: id, Action: resolve(at, attr(n, "action")), Enctype: attr(n, "enctype")}
				if cur.Enctype == "" {
					cur.Enctype = "application/x-www-form-urlencoded"
				}
				p.Forms = append(p.Forms, cur)
				forms[id] = cur
				for c := n.FirstChild; c != nil; c = c.NextSibling {
					walk(c)
				}
				cur = nil
				return
			case "input":
				typ := strings.ToLower(attr(n, "type"))
				if typ == "" {
					typ = "text"
				}
				name := attr(n, "name")
				if cur == nil || name == "" || has(n, "disabled") {
					break
				}
				switch typ {
				case "submit", "image":
					cur.Controls = append(cur.Controls, Control{ID: name, Kind: "submit"})
				case "button", "reset":
				default:
					v := attr(n, "value")
					if (typ == "checkbox" || typ == "radio") && !has(n, "value") {
						v = "on"
					}
					cur.Fields = append(cur.Fields, Field{Name: name, Type: typ, Value: v, Checked: has(n, "checked")})
				}
			case "select":
				name := attr(n, "name")
				if cur == nil || name == "" || has(n, "disabled") {
					break
				}
				if has(n, "multiple") { // a browser sends each selected option, or nothing
					var each func(*html.Node)
					each = func(o *html.Node) {
						if o.Type == html.ElementNode && o.Data == "option" && has(o, "selected") {
							cur.Fields = append(cur.Fields, Field{Name: name, Type: "select-multiple", Value: attr(o, "value"), Checked: true})
						}
						for c := o.FirstChild; c != nil; c = c.NextSibling {
							each(c)
						}
					}
					each(n)
					return
				}
				f := Field{Name: name, Type: "select"}
				selected := false
				var each func(*html.Node)
				each = func(o *html.Node) {
					if o.Type == html.ElementNode && o.Data == "option" {
						v := attr(o, "value")
						if !has(o, "value") {
							v = text(o)
						}
						f.Options = append(f.Options, Option{v, text(o)})
						if has(o, "selected") && !selected {
							f.Value, selected = v, true
						}
					}
					for c := o.FirstChild; c != nil; c = c.NextSibling {
						each(c)
					}
				}
				each(n)
				if !selected && len(f.Options) > 0 {
					f.Value = f.Options[0].Value
				}
				cur.Fields = append(cur.Fields, f)
				return
			case "textarea":
				if name := attr(n, "name"); cur != nil && name != "" && !has(n, "disabled") {
					cur.Fields = append(cur.Fields, Field{Name: name, Type: "textarea", Value: text(n)})
				}
				return
			case "a":
				on := attr(n, "onclick")
				if m := commandLink.FindStringSubmatch(on); m != nil && m[2] == id {
					later = append(later, pending{m[1], Control{ID: id, Kind: "command"}})
				} else if m := hyperlinkSubmit.FindStringSubmatchIndex(on); m != nil && id != "" && !strings.Contains(on[:m[0]], "return false") {
					c := Control{ID: id, Kind: "link"}
					for _, q := range quoted.FindAllStringSubmatch(on[m[4]:m[5]], -1) {
						c.Params = append(c.Params, q[1])
					}
					later = append(later, pending{on[m[2]:m[3]], c})
				}
			}
			if strings.HasSuffix(id, ":_columnHeader") {
				col := strings.TrimSuffix(id, ":_columnHeader")
				if i := strings.LastIndex(col, ":"); i > 0 {
					group := col[:i]
					t := tables[group]
					if t == nil {
						t = &Table{ID: group}
						tables[group] = t
						order = append(order, group)
					}
					t.Columns = append(t.Columns, Column{ID: col[i+1:], Header: text(n)})
				}
			} else if strings.HasSuffix(id, "Pf_tituloMsg:gridConfirmacao") {
				p.Question = p.Question || !slices.Contains(strings.Fields(attr(n, "class")), "hidden")
			} else if strings.HasSuffix(id, "Pf_tituloMsg:stMsg") && p.Message == "" {
				p.Message = text(n)
			} else if m := cellID.FindStringSubmatch(id); m != nil {
				row, _ := strconv.Atoi(m[2])
				k := cell{m[1], row, m[3]}
				if _, seen := cells[k]; !seen {
					cells[k] = cellText(n)
				}
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(root)
	for _, l := range later {
		if f := forms[l.form]; f != nil {
			f.Controls = append(f.Controls, l.c)
		}
	}
	for _, g := range order {
		t := tables[g]
		// A row's index counts from the first result, not from the page: page 2 may start at 11.
		var rows []int
		for k := range cells {
			if k.group == g && !slices.Contains(rows, k.row) {
				rows = append(rows, k.row)
			}
		}
		slices.Sort(rows)
		for _, row := range rows {
			var r []string
			found := false
			for _, c := range t.Columns {
				v, ok := cells[cell{g, row, c.ID}]
				found = found || ok
				r = append(r, v)
			}
			if found {
				t.Rows = append(t.Rows, r)
			}
		}
		p.Tables = append(p.Tables, t)
	}
	return p, nil
}

// Form returns the page's form with the id.
func (p *Page) Form(id string) *Form {
	for _, f := range p.Forms {
		if f.ID == id {
			return f
		}
	}
	return nil
}

// Find returns the form and the control whose id ends with suffix, such as ":Pf_menu:LINK910".
func (p *Page) Find(suffix string) (*Form, Control, bool) {
	for _, f := range p.Forms {
		for _, c := range f.Controls {
			if c.ID == suffix || strings.HasSuffix(c.ID, ":"+strings.TrimPrefix(suffix, ":")) {
				return f, c, true
			}
		}
	}
	return nil, Control{}, false
}

// Table returns the page's table with the id.
func (p *Page) Table(id string) *Table {
	for _, t := range p.Tables {
		if t.ID == id {
			return t
		}
	}
	return nil
}

// SignedIn reports whether the page is inside SIGO's reserved area: it offers to sign out.
func (p *Page) SignedIn() bool {
	_, _, ok := p.Find("Pf_header:linkSair")
	return ok
}

// multipart reports whether a browser posts the form as multipart/form-data: when it says so, or when it
// has a file field, which SIGO's script upload_setEncodingType turns it into on loading.
func (f *Form) multipart() bool {
	if strings.HasPrefix(f.Enctype, "multipart/") {
		return true
	}
	for _, x := range f.Fields {
		if x.Type == "file" {
			return true
		}
	}
	return false
}

// Field returns the form's field with the name.
func (f *Form) Field(name string) (Field, bool) {
	for _, x := range f.Fields {
		if x.Name == name {
			return x, true
		}
	}
	return Field{}, false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}

func has(n *html.Node, key string) bool {
	for _, a := range n.Attr {
		if a.Key == key {
			return true
		}
	}
	return false
}

// cellText is a table cell's text or, for a cell that shows a checkbox (SIGO's yes or no), "true" or "false".
func cellText(n *html.Node) string {
	if t := text(n); t != "" {
		return t
	}
	var box *html.Node
	var find func(*html.Node)
	find = func(c *html.Node) {
		if box != nil {
			return
		}
		if c.Type == html.ElementNode && c.Data == "input" && strings.EqualFold(attr(c, "type"), "checkbox") {
			box = c
			return
		}
		for x := c.FirstChild; x != nil; x = x.NextSibling {
			find(x)
		}
	}
	find(n)
	if box == nil {
		return ""
	}
	if has(box, "checked") {
		return "true"
	}
	return "false"
}

// text is the node's text, its white space collapsed.
func text(n *html.Node) string {
	var b strings.Builder
	var each func(*html.Node)
	each = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
			b.WriteByte(' ')
		}
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			each(c)
		}
	}
	each(n)
	return strings.Join(strings.Fields(strings.ReplaceAll(b.String(), " ", " ")), " ")
}

func resolve(at *url.URL, ref string) string {
	if at == nil {
		return ref
	}
	u, err := at.Parse(ref)
	if err != nil {
		return ref
	}
	return u.String()
}
