package xlsx

import (
	"archive/zip"
	"bytes"
	"io"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

func TestWriteThenRead(t *testing.T) {
	in := []Sheet{
		{Name: "CMOFP", Rows: [][]string{{"Tipo Linha", "Código", "Designação"}, {"CMOFP", "M01", "Ética & <deveres> “legais”"}}},
		{Name: "Outra", Rows: [][]string{{"a"}, nil, {"", "b"}}},
	}
	var b bytes.Buffer
	if err := Write(&b, in...); err != nil {
		t.Fatal(err)
	}
	out, err := Read(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out[0], in[0]) || out[1].Name != "Outra" || out[1].Rows[2][1] != "b" {
		t.Fatalf("got %#v", out)
	}
}

func TestColumns(t *testing.T) {
	for i, want := range map[int]string{0: "A", 25: "Z", 26: "AA", 27: "AB", 29: "AD", 701: "ZZ", 702: "AAA"} {
		if got := Column(i); got != want {
			t.Errorf("Column(%d) = %s, want %s", i, got, want)
		}
		if got := ColumnIndex(want + "12"); got != i {
			t.Errorf("ColumnIndex(%s12) = %d, want %d", want, got, i)
		}
	}
}

// A row's r and a cell's r are optional: without them, each follows the one before.
func TestReadWithoutReferences(t *testing.T) {
	var b bytes.Buffer
	if err := Write(&b, Sheet{Name: "S", Rows: [][]string{{"a", "b"}, {"c", "d"}}}); err != nil {
		t.Fatal(err)
	}
	zr, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	zw := zip.NewWriter(&out)
	refs := regexp.MustCompile(` r="[A-Z]*[0-9]+"`)
	for _, f := range zr.File {
		rc, _ := f.Open()
		data, _ := io.ReadAll(rc)
		rc.Close()
		if strings.HasPrefix(f.Name, "xl/worksheets/") {
			data = refs.ReplaceAll(data, nil)
		}
		w, _ := zw.Create(f.Name)
		w.Write(data)
	}
	zw.Close()
	sheets, err := Read(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil || len(sheets) != 1 || !reflect.DeepEqual(sheets[0].Rows, [][]string{{"a", "b"}, {"c", "d"}}) {
		t.Fatalf("%v %q", err, sheets)
	}
}
