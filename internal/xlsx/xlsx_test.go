package xlsx

import (
	"bytes"
	"reflect"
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
