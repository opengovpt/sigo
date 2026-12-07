package sigo

import (
	"slices"
	"testing"
)

func TestCertificateOnlyForAPass(t *testing.T) {
	a := action()
	issued := day(2026, 3, 20)
	for name, r := range map[string]*Result{"not assessed": nil, "no pass": {Passed: false}} {
		en := a.Enrolments[0]
		en.Result = r
		_, err := NewCertificate(a, en, 1, issued)
		if got := fields(t, err); !slices.Equal(got, []string{"Enrolment.Result"}) {
			t.Errorf("%s: problems on %v", name, got)
		}
	}
}

func TestCertificateFields(t *testing.T) {
	a := action()
	c, err := NewCertificate(a, a.Enrolments[0], 7, day(2026, 3, 20))
	if err != nil {
		t.Fatal(err)
	}
	if c.Number() != "7/2026" || c.Acronym != "EXF" {
		t.Errorf("number %q %q, want 7/2026 EXF", c.Number(), c.Acronym)
	}
	if c.Hours != 25 || !c.Completed.Equal(a.End) || c.Place != "Braga" {
		t.Errorf("hours %v, completed %v, place %q", c.Hours, c.Completed, c.Place)
	}
	if c.TraineeName != "Ana Maria Costa Pereira" || c.Birthplace != "Guimarães" || c.IDType != CC {
		t.Errorf("trainee fields: %+v", c)
	}
	want := []Line{{"Riscos profissionais", 12.5, "16"}, {"Equipamentos de proteção", 12.5, "17"}}
	if !slices.Equal(c.Lines, want) {
		t.Errorf("lines %v, want %v", c.Lines, want)
	}
}

func TestCertificateRejectsBadNumberAndDate(t *testing.T) {
	a := action()
	_, err := NewCertificate(a, a.Enrolments[0], 0, day(2026, 3, 12))
	if got := fields(t, err); !slices.Equal(got, []string{"Seq", "Issued"}) {
		t.Errorf("problems on %v", got)
	}
}
