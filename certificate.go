package sigo

import (
	"fmt"
	"time"
)

// Certificate holds the fields of the "Certificado de Formação Profissional"
// in the annex to Portaria 474/2010, in the order the model prints them.
// The model also carries the entity's logo, a signature with a stamp or
// white seal, and, for funded training only, the funding programme's logo;
// those are not data.
type Certificate struct {
	TraineeName  string    // "Certifica-se que (nome)"
	Birthplace   string    // "natural de (concelho)"
	BirthDate    time.Time // "nascido/a em"
	IDNumber     string    // "titular do nº de identificação"
	IDType       IDType    // "(Cartão de cidadão/BI/Passaporte)"
	IDValidUntil time.Time // "válido até"
	Course       string    // "concluiu com aproveitamento o curso de Formação Profissional (designação do curso)"
	Completed    time.Time // "em (dia/mês/ano)": the action's last day
	Hours        float64   // "com a duração de ___ horas"
	Place        string    // place of issue
	Issued       time.Time // date of issue
	Seq          int       // "nº sequencial"
	Year         int       // "ano": the year of issue
	Acronym      string    // "sigla da entidade emitente"
	Lines        []Line    // "Estrutura curricular"
}

// Line is one row of the certificate's "Estrutura curricular".
type Line struct {
	Module string  // "Unidades de Formação/Módulos/Outras Designações"
	Hours  float64 // "Horas"
	Grade  string  // "Classificação", when applicable
}

// Number is the certificate number as the model prints it, "nº
// sequencial/ano", such as "12/2026". The entity's acronym goes under it.
func (c Certificate) Number() string { return fmt.Sprintf("%d/%d", c.Seq, c.Year) }

// NewCertificate builds the certificate for one enrolment of the action,
// numbered seq in the year it is issued. The model certifies completion
// "com aproveitamento" only, so an enrolment without a passing result gets
// Problems, as does any other problem with the action or the enrolment.
func NewCertificate(a Action, en Enrolment, seq int, issued time.Time) (Certificate, error) {
	var c checker
	c.action(a)
	c.enrolment("Enrolment", a, en)
	if en.Result == nil || !en.Result.Passed {
		c.add("Enrolment.Result", "a certificate needs a pass (aproveitamento)")
	}
	if seq < 1 {
		c.add("Seq", "must be 1 or more")
	}
	if c.date("Issued", issued) && !a.End.IsZero() && before(issued, a.End) {
		c.add("Issued", "before the action ends")
	}
	if err := c.err(); err != nil {
		return Certificate{}, err
	}
	t := en.Trainee
	cert := Certificate{
		TraineeName:  t.FullName,
		Birthplace:   t.Birthplace,
		BirthDate:    t.BirthDate,
		IDNumber:     t.IDNumber,
		IDType:       t.IDType,
		IDValidUntil: t.IDValidUntil,
		Course:       a.Course,
		Completed:    a.End,
		Hours:        a.Hours(),
		Place:        a.Entity.Place,
		Issued:       issued,
		Seq:          seq,
		Year:         issued.Year(),
		Acronym:      a.Entity.Acronym,
	}
	for _, m := range a.Modules {
		cert.Lines = append(cert.Lines, Line{m.Name, m.Hours, en.Result.ModuleGrades[m.Name]})
	}
	return cert, nil
}
