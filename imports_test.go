package sigo

import (
	"bytes"
	"errors"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/septagon-oss/sigo/internal/xlsx"
)

func read(t *testing.T, b []byte) map[string][][]string {
	t.Helper()
	sheets, err := xlsx.Read(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string][][]string{}
	var names []string
	for _, s := range sheets {
		out[s.Name] = s.Rows
		names = append(names, s.Name)
	}
	out["(order)"] = [][]string{names}
	return out
}

func fields(t *testing.T, err error) []string {
	t.Helper()
	var p Problems
	if !errors.As(err, &p) {
		t.Fatalf("want Problems, got %v", err)
	}
	var f []string
	for _, x := range p {
		f = append(f, x.Field)
	}
	return f
}

func trainee() ImportTrainee {
	return ImportTrainee{
		Name: "Maria Exemplo Teste", BirthDate: day(1990, 3, 14), Sex: "F",
		Document: "C", DocumentNumber: "00000000 0 ZZ4", DocumentValidUntil: day(2031, 1, 1),
		NIF: "123456789", Nationality: "PT", Origin: "PT", Birthplace: "0105",
		PostalCode: "3800-123", Street: "Rua Exemplo, 1", Locality: "Aveiro",
	}
}

func TestWriteTraineesFillsSIGOsColumns(t *testing.T) {
	var b bytes.Buffer
	if err := WriteTrainees(&b, []ImportTrainee{trainee()}); err != nil {
		t.Fatal(err)
	}
	got := read(t, b.Bytes())["CFORM"]
	if !reflect.DeepEqual(got[0], traineesBook[0].Header) {
		t.Fatalf("header %q", got[0])
	}
	cell := func(h string) string {
		i := slices.Index(got[0], h)
		if i < 0 || i >= len(got[1]) {
			return ""
		}
		return got[1][i]
	}
	for h, want := range map[string]string{
		"Tipo Linha": "CFORM", "Data Nascimento": "1990/03/14", "Número Doc Identificacão": "00000000",
		"check Digit Cartão Cidadão": "0ZZ4", "Código Distrito Naturalidade": "01", "Código Concelho Naturalidade": "05",
		"Morada-Cp4": "3800", "Morada-Cp3": "123", "Nif": "123456789",
	} {
		if cell(h) != want {
			t.Errorf("%s = %q, want %q", h, cell(h), want)
		}
	}
}

func TestWriteActionsKeepsTheTemplatesSheets(t *testing.T) {
	var b bytes.Buffer
	a := ImportAction{Start: day(2027, 1, 5), End: day(2027, 3, 5), Course: "BCFT01", Regime: "D", Plan: []string{"M01", "M02"}}
	if err := WriteActions(&b, []ImportAction{a}); err != nil {
		t.Fatal(err)
	}
	got := read(t, b.Bytes())
	if want := []string{"EFA", "FM", "OFP", "FCB", "PFOL"}; !reflect.DeepEqual(got["(order)"][0], want) {
		t.Fatalf("sheets %q, want %q", got["(order)"][0], want)
	}
	row := got["OFP"][1]
	if row[0] != "CAOFP" || row[1] != "P" || row[2] != "2027/01/05" || row[6] != "(M01|0);(M02|1)" {
		t.Errorf("row %q", row)
	}
	if len(got["EFA"]) != 1 {
		t.Errorf("EFA holds %d rows, want its header only", len(got["EFA"]))
	}
}

func TestWriteModulesAndCourses(t *testing.T) {
	var b bytes.Buffer
	if err := WriteModules(&b, []ImportModule{{Code: "M01", Area: "345", Name: "Deveres", Active: true, Assessment: "QT", Minutes: 90}}); err != nil {
		t.Fatal(err)
	}
	if row := read(t, b.Bytes())["CMOFP"][1]; !reflect.DeepEqual(row, []string{"CMOFP", "M01", "345", "Deveres", "S", "QT", "90"}) {
		t.Errorf("module row %q", row)
	}
	b.Reset()
	if err := WriteCourses(&b, []ImportCourse{{Code: "BCFT01", Area: "090", Name: "Prevenção", Active: true, Scale: "0..20", FinalGrade: true, Modules: []string{"M01"}}}); err != nil {
		t.Fatal(err)
	}
	if row := read(t, b.Bytes())["CCOFP"][1]; !reflect.DeepEqual(row, []string{"CCOFP", "BCFT01", "90", "Prevenção", "S", "0..20", "S", "N", "", "(M01|0)"}) {
		t.Errorf("course row %q", row)
	}
}

func TestImportsReportEveryProblemAndWriteNothing(t *testing.T) {
	bad := trainee()
	bad.Name, bad.Sex, bad.DocumentNumber, bad.NIF, bad.Birthplace, bad.PostalCode = "M. Exemplo", "X", "00000000 0 ZZ5", "123456780", "", "3800"
	var b bytes.Buffer
	err := WriteTrainees(&b, []ImportTrainee{trainee(), bad})
	want := []string{"Trainees[1].Name", "Trainees[1].Sex", "Trainees[1].DocumentNumber", "Trainees[1].NIF", "Trainees[1].Birthplace", "Trainees[1].PostalCode"}
	if got := fields(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("problems in %q, want %q", got, want)
	}
	if b.Len() != 0 {
		t.Error("wrote a file although a row was wrong")
	}
	err = WriteModules(&b, []ImportModule{{Code: "MÓDULO 1", Area: "123", Name: "", Assessment: "QQ"}})
	want = []string{"Modules[0].Code", "Modules[0].Area", "Modules[0].Name", "Modules[0].Assessment", "Modules[0].Minutes"}
	if got := fields(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("problems in %q, want %q", got, want)
	}
	err = WriteActions(&b, []ImportAction{{Start: day(2027, 3, 5), End: day(2027, 1, 5), Course: "C1", Regime: "D", Plan: []string{"M1"}, Venue: "Outro local"}})
	want = []string{"Actions[0].End", "Actions[0].PostalCode", "Actions[0].Street", "Actions[0].Locality"}
	if got := fields(t, err); !reflect.DeepEqual(got, want) {
		t.Errorf("problems in %q, want %q", got, want)
	}
	if err := WriteCourses(&b, nil); err == nil {
		t.Error("an empty import should be refused")
	}
}

func TestTheListsAreSIGOs(t *testing.T) {
	for name, l := range map[string][]Code{"Countries": Countries, "Concelhos": Concelhos, "Funding": Funding, "DocumentSubtypes": DocumentSubtypes, "Issuers": Issuers, "Schooling": Schooling} {
		seen := map[string]bool{}
		for _, c := range l {
			if c.Code == "" || c.Name == "" || seen[c.Code] {
				t.Errorf("%s: empty or repeated %q", name, c.Code)
			}
			seen[c.Code] = true
		}
	}
	if c, _ := Find(Concelhos, "0101"); c.Name != "Águeda" {
		t.Errorf("0101 is %q", c.Name)
	}
	if len(Concelhos) != 308 {
		t.Errorf("%d concelhos", len(Concelhos))
	}
}

// An action's dates count by the day, and a missing start does not hide a missing end.
func TestWriteActionsDates(t *testing.T) {
	a := ImportAction{Course: "BCFT01", Regime: "D", Plan: []string{"M01"}}
	if got := fields(t, WriteActions(new(bytes.Buffer), []ImportAction{a})); !slices.Equal(got, []string{"Actions[0].Start", "Actions[0].End"}) {
		t.Errorf("no dates: %q", got)
	}
	a.Start, a.End = day(2027, 1, 5).Add(18*time.Hour), day(2027, 1, 5).Add(9*time.Hour)
	if err := WriteActions(new(bytes.Buffer), []ImportAction{a}); err != nil {
		t.Errorf("a one-day action: %v", err)
	}
	a.End = day(2027, 1, 4)
	if got := fields(t, WriteActions(new(bytes.Buffer), []ImportAction{a})); !slices.Equal(got, []string{"Actions[0].End"}) {
		t.Errorf("an end before the start: %q", got)
	}
}
