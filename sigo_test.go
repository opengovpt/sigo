package sigo

import (
	"errors"
	"slices"
	"testing"
	"time"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// action returns a valid action with two trainees, one of them assessed.
// Every number in it is made up; the check digits are computed.
func action() Action {
	return Action{
		Entity: Entity{Name: "Exemplo Formação, Lda.", Acronym: "EXF", NIPC: "512345678", Place: "Braga"},
		Course: "Segurança e saúde no trabalho",
		Area:   "862",
		Regime: "Pós-laboral",
		Start:  day(2026, 3, 2),
		End:    day(2026, 3, 13),
		Modules: []Module{
			{Name: "Riscos profissionais", Hours: 12.5},
			{Name: "Equipamentos de proteção", Hours: 12.5},
		},
		Enrolments: []Enrolment{
			{
				Trainee: Trainee{
					FullName:     "Ana Maria Costa Pereira",
					BirthDate:    day(1990, 5, 17),
					Birthplace:   "Guimarães",
					IDType:       CC,
					IDNumber:     "12345678 9 ZY3",
					IDValidUntil: day(2030, 1, 31),
					NIF:          "212345672",
					PostalCode:   "4700-123",
					Schooling:    "12.º ano",
				},
				WorkStatus: "Empregado por conta de outrem",
				Result:     &Result{Passed: true, ModuleGrades: map[string]string{"Riscos profissionais": "16", "Equipamentos de proteção": "17"}},
			},
			{
				Trainee: Trainee{
					FullName:     "Rui Pedro dos Santos",
					BirthDate:    day(1985, 11, 2),
					Birthplace:   "Lisboa",
					IDType:       Passport,
					IDNumber:     "X1234567",
					IDValidUntil: day(2028, 6, 30),
					PostalCode:   "1000-001",
					Schooling:    "Licenciatura",
				},
				WorkStatus: "Desempregado",
			},
		},
	}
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

func TestValidNIF(t *testing.T) {
	for _, tc := range []struct {
		nif  string
		want bool
	}{
		{"500697256", true},  // EDP - Energias de Portugal, public NIPC
		{"504499777", true},  // Galp Energia SGPS, public NIPC
		{"123456789", true},  // worked example: 12345678 sums to 156, 156 mod 11 = 2, check 9
		{"100000010", true},  // remainder 0 gives check digit 0
		{"100000070", true},  // remainder 1 gives check digit 0
		{"500697257", false}, // wrong check digit
		{"100000071", false}, // remainder 1 must not give 10 or 1
		{"000000000", false}, // passes the sum but no NIF starts with 0
		{"12345678", false},
		{"1234567890", false},
		{"12345678a", false},
		{"", false},
	} {
		if got := ValidNIF(tc.nif); got != tc.want {
			t.Errorf("ValidNIF(%q) = %v, want %v", tc.nif, got, tc.want)
		}
	}
}

func TestValidCC(t *testing.T) {
	for _, tc := range []struct {
		number string
		want   bool
	}{
		{"00000000 0 ZZ4", true}, // python-stdnum's documented example
		{"000000000ZZ4", true},
		{"00000000-0 zz4", true}, // dashes, spaces and case are ignored
		{"12345678 9 ZY3", true},
		{"98765432 1 ZX5", true},
		{"00000000 0 ZZ3", false}, // wrong last check digit
		{"12345678 9 ZY4", false},
		{"00000000 A ZZ4", false}, // letter where the civil number's check digit goes
		{"00000000 0 ZZA", false}, // letter as the last check digit
		{"00000000 0 ZZ", false},
		{"", false},
	} {
		if got := ValidCC(tc.number); got != tc.want {
			t.Errorf("ValidCC(%q) = %v, want %v", tc.number, got, tc.want)
		}
	}
}

func TestValidPostalCode(t *testing.T) {
	for _, tc := range []struct {
		code string
		want bool
	}{
		{"4700-123", true},
		{"1000-001", true},
		{"1000001", false},
		{"1000 001", false},
		{"1000-01", false},
		{"0000-000", false},
	} {
		if got := ValidPostalCode(tc.code); got != tc.want {
			t.Errorf("ValidPostalCode(%q) = %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestValidFullName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Ana Maria Costa Pereira", true},
		{"Rui Pedro dos Santos", true},
		{"Joana d'Almeida e Castro", true},
		{"Ana M. Pereira", false},
		{"Ana M Pereira", false},
		{"Pereira", false},
		{"Ana Pereira 2", false},
		{"   ", false},
	} {
		if got := ValidFullName(tc.name); got != tc.want {
			t.Errorf("ValidFullName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestValidateAcceptsAValidAction(t *testing.T) {
	if err := action().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateReportsEveryProblemAtOnce(t *testing.T) {
	a := action()
	a.Entity.NIPC = "512345679"
	a.Area = "999X"
	a.Regime = ""
	a.End = day(2026, 3, 1)
	a.Modules = append(a.Modules, Module{Name: "Riscos profissionais", Hours: 0})
	tr := &a.Enrolments[0].Trainee
	tr.FullName = "Ana M. Pereira"
	tr.IDNumber = "12345678 9 ZY4"
	tr.NIF = "212345670"
	tr.PostalCode = "4700123"
	a.Enrolments[0].Result.ModuleGrades["Primeiros socorros"] = "15"
	a.Enrolments[1].Trainee.IDType = ""
	a.Enrolments[1].WorkStatus = ""

	want := []string{
		"Entity.NIPC",
		"Area",
		"Regime",
		"End",
		"Modules[2].Name",
		"Modules[2].Hours",
		"Enrolments[0].Trainee.FullName",
		"Enrolments[0].Trainee.IDNumber",
		"Enrolments[0].Trainee.NIF",
		"Enrolments[0].Trainee.PostalCode",
		"Enrolments[0].Result.ModuleGrades",
		"Enrolments[1].Trainee.IDType",
		"Enrolments[1].WorkStatus",
	}
	if got := fields(t, a.Validate()); !slices.Equal(got, want) {
		t.Errorf("problems on\n%v\nwant\n%v", got, want)
	}
}

func TestValidateRequiresEveryField(t *testing.T) {
	got := fields(t, Action{Enrolments: []Enrolment{{}}}.Validate())
	want := []string{
		"Entity.Name", "Entity.Acronym", "Entity.Place", "Entity.NIPC",
		"Course", "Area", "Regime", "Start", "End", "Modules",
		"Enrolments[0].Trainee.FullName", "Enrolments[0].Trainee.BirthDate",
		"Enrolments[0].Trainee.Birthplace", "Enrolments[0].Trainee.IDType",
		"Enrolments[0].Trainee.IDValidUntil", "Enrolments[0].Trainee.PostalCode",
		"Enrolments[0].Trainee.Schooling", "Enrolments[0].WorkStatus",
	}
	if !slices.Equal(got, want) {
		t.Errorf("problems on\n%v\nwant\n%v", got, want)
	}
}

func TestIDDocumentMustBeValidOnTheLastDay(t *testing.T) {
	a := action()
	a.Enrolments[0].Trainee.IDValidUntil = a.End // valid through the last day
	if err := a.Validate(); err != nil {
		t.Fatalf("valid on the last day: %v", err)
	}
	a.Enrolments[0].Trainee.IDValidUntil = a.End.AddDate(0, 0, -1)
	if got := fields(t, a.Validate()); !slices.Equal(got, []string{"Enrolments[0].Trainee.IDValidUntil"}) {
		t.Errorf("expired the day before: problems on %v", got)
	}
}

func TestDatesInOrder(t *testing.T) {
	a := action()
	a.End = a.Start // a one-day action
	a.Enrolments[0].Trainee.BirthDate = a.Start
	if got := fields(t, a.Validate()); !slices.Equal(got, []string{"Enrolments[0].Trainee.BirthDate"}) {
		t.Errorf("problems on %v", got)
	}
}

func TestAreaName(t *testing.T) {
	if name, ok := AreaName("481"); !ok || name != "Ciências informáticas" {
		t.Errorf("AreaName(481) = %q, %v", name, ok)
	}
	if _, ok := AreaName("482 "); ok {
		t.Error("a code with a trailing space must not match")
	}
	if len(areas) != 116 {
		t.Errorf("Portaria 256/2005 lists 116 codes, got %d", len(areas))
	}
}
