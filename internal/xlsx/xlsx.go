// Package xlsx reads and writes the plain workbooks SIGO's imports use: named sheets of text cells, and
// nothing else (no styles, formulas or dates as numbers). It uses only the standard library.
package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// Sheet is one worksheet: its name and its rows of cells, row 0 first.
type Sheet struct {
	Name string
	Rows [][]string
}

// Write writes a workbook with these sheets, every cell a string.
func Write(w io.Writer, sheets ...Sheet) error {
	z := zip.NewWriter(w)
	put := func(name, body string) error {
		f, err := z.Create(name)
		if err != nil {
			return err
		}
		_, err = io.WriteString(f, xml.Header+body)
		return err
	}
	var types, books, rels strings.Builder
	for i, s := range sheets {
		n := i + 1
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, n)
		fmt.Fprintf(&books, `<sheet name="%s" sheetId="%d" r:id="rId%d"/>`, esc(s.Name), n, n)
		fmt.Fprintf(&rels, `<Relationship Id="rId%d" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/worksheet" Target="worksheets/sheet%d.xml"/>`, n, n)
		var data strings.Builder
		for r, row := range s.Rows {
			fmt.Fprintf(&data, `<row r="%d">`, r+1)
			for c, v := range row {
				if v == "" {
					continue
				}
				fmt.Fprintf(&data, `<c r="%s%d" t="inlineStr"><is><t xml:space="preserve">%s</t></is></c>`, Column(c), r+1, esc(v))
			}
			data.WriteString(`</row>`)
		}
		if err := put(fmt.Sprintf("xl/worksheets/sheet%d.xml", n),
			`<worksheet xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main"><sheetData>`+data.String()+`</sheetData></worksheet>`); err != nil {
			return err
		}
	}
	for _, p := range [][2]string{
		{"[Content_Types].xml", `<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>` + types.String() + `</Types>`},
		{"_rels/.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", `<workbook xmlns="http://schemas.openxmlformats.org/spreadsheetml/2006/main" xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships"><sheets>` + books.String() + `</sheets></workbook>`},
		{"xl/_rels/workbook.xml.rels", `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">` + rels.String() + `</Relationships>`},
	} {
		if err := put(p[0], p[1]); err != nil {
			return err
		}
	}
	return z.Close()
}

// Read reads every sheet of a workbook as text, as Excel shows each cell's value.
func Read(r io.ReaderAt, size int64) ([]Sheet, error) {
	z, err := zip.NewReader(r, size)
	if err != nil {
		return nil, err
	}
	file := func(name string) ([]byte, error) {
		for _, f := range z.File {
			if f.Name == name {
				rc, err := f.Open()
				if err != nil {
					return nil, err
				}
				defer rc.Close()
				return io.ReadAll(rc)
			}
		}
		return nil, fmt.Errorf("xlsx: no %s", name)
	}
	var shared []string
	if b, err := file("xl/sharedStrings.xml"); err == nil {
		var sst struct {
			SI []struct {
				T string   `xml:"t"`
				R []string `xml:"r>t"`
			} `xml:"si"`
		}
		if err := xml.Unmarshal(b, &sst); err != nil {
			return nil, err
		}
		for _, si := range sst.SI {
			shared = append(shared, si.T+strings.Join(si.R, ""))
		}
	}
	b, err := file("xl/workbook.xml")
	if err != nil {
		return nil, err
	}
	var wb struct {
		Sheets []struct {
			Name string `xml:"name,attr"`
			RID  string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := xml.Unmarshal(b, &wb); err != nil {
		return nil, err
	}
	b, err = file("xl/_rels/workbook.xml.rels")
	if err != nil {
		return nil, err
	}
	var rels struct {
		R []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := xml.Unmarshal(b, &rels); err != nil {
		return nil, err
	}
	target := map[string]string{}
	for _, r := range rels.R {
		t := strings.TrimPrefix(r.Target, "/")
		if !strings.HasPrefix(t, "xl/") {
			t = path.Join("xl", t)
		}
		target[r.ID] = t
	}
	var out []Sheet
	for _, s := range wb.Sheets {
		b, err := file(target[s.RID])
		if err != nil {
			return nil, err
		}
		var ws struct {
			Rows []struct {
				R     int `xml:"r,attr"`
				Cells []struct {
					Ref    string   `xml:"r,attr"`
					T      string   `xml:"t,attr"`
					V      string   `xml:"v"`
					Inline string   `xml:"is>t"`
					Runs   []string `xml:"is>r>t"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := xml.NewDecoder(bytes.NewReader(b)).Decode(&ws); err != nil {
			return nil, err
		}
		sh := Sheet{Name: s.Name}
		for _, row := range ws.Rows {
			if row.R < 1 { // r is optional: such a row follows the one before
				row.R = len(sh.Rows) + 1
			}
			for len(sh.Rows) < row.R {
				sh.Rows = append(sh.Rows, nil)
			}
			cells := &sh.Rows[row.R-1]
			for _, c := range row.Cells {
				col := ColumnIndex(c.Ref)
				if col < 0 { // so is a cell's: it follows the one before
					col = len(*cells)
				}
				v := c.V
				switch c.T {
				case "s":
					if i, err := strconv.Atoi(c.V); err == nil && i < len(shared) {
						v = shared[i]
					}
				case "inlineStr":
					v = c.Inline + strings.Join(c.Runs, "")
				}
				for len(*cells) <= col {
					*cells = append(*cells, "")
				}
				(*cells)[col] = v
			}
		}
		out = append(out, sh)
	}
	return out, nil
}

// Column names the column at index i, from 0: A, B, …, Z, AA, AB, ….
func Column(i int) string {
	s := ""
	for i++; i > 0; i = (i - 1) / 26 {
		s = string(rune('A'+(i-1)%26)) + s
	}
	return s
}

// ColumnIndex is the index of a cell reference's column, from 0: "AB12" is 27.
func ColumnIndex(ref string) int {
	n := 0
	for _, r := range ref {
		if r < 'A' || r > 'Z' {
			break
		}
		n = n*26 + int(r-'A'+1)
	}
	return n - 1
}

func esc(s string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(s))
	return b.String()
}
