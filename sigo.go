// Package sigo models what a training entity records in SIGO, the Portuguese state system for training
// actions, trainees and the training certificate of Portaria 474/2010, and prepares it for SIGO.
//
// SIGO has no public API. It imports Excel files on four screens, and this package writes them:
// WriteModules, WriteCourses, WriteActions and WriteTrainees check every row against SIGO's rules and code
// lists (lists.go, and lists_gen.go generated from SIGO's own templates) and write nothing when a row is
// wrong. What SIGO cannot import, enrolments and results, a person types in: EntrySheet lists it screen by
// screen. NewCertificate builds the certificate's fields. Dates use only their year, month and day.
//
// The package uses only the standard library. Talking to SIGO itself is the service sigod's work.
package sigo

import "time"

// Entity is the training entity that registers the action in SIGO and
// issues the certificate.
type Entity struct {
	Name    string // legal name
	Acronym string // "sigla da entidade emitente", printed under the certificate number
	NIPC    string // tax number of the entity (NIF of a sole trader)
	Place   string // locality printed before the issue date on the certificate
}

// Action is one training action of "Outra Formação Profissional" (training
// outside the Catálogo Nacional de Qualificações), with its modules and the
// trainees enrolled in it.
type Action struct {
	Entity     Entity
	Course     string    // "designação do curso"
	Area       string    // CNAEF education and training area, three digits (Portaria 256/2005)
	Regime     string    // "regime de funcionamento", as SIGO's list names it
	Start, End time.Time // first and last day of training
	Code       string    // SIGO's "código administrativo", known once SIGO saves the action
	Modules    []Module
	Enrolments []Enrolment
}

// Module is a curricular unit or module of the course: one line of the
// certificate's "Estrutura curricular".
type Module struct {
	Name  string
	Hours float64
}

// Hours is the action's duration: the sum of its modules' hours.
func (a Action) Hours() float64 {
	var h float64
	for _, m := range a.Modules {
		h += m.Hours
	}
	return h
}

// IDType is the identity document named on the certificate.
type IDType string

// The identity documents the certificate model names.
const (
	CC       IDType = "Cartão de Cidadão"
	BI       IDType = "Bilhete de Identidade"
	Passport IDType = "Passaporte"
)

// Trainee holds what the certificate prints about a person and what SIGO's
// trainee screen asks for, as far as public sources show.
type Trainee struct {
	FullName     string // full name, no abbreviations
	BirthDate    time.Time
	Birthplace   string // "natural de (concelho)"
	IDType       IDType
	IDNumber     string // as printed on the document; for a CC, the 12-character document number
	IDValidUntil time.Time
	NIF          string // optional; checked when present
	PostalCode   string // 0000-000
	Address      string // optional; SIGO accepts the postal code alone
	Schooling    string // highest schooling completed, as SIGO's list names it
}

// Enrolment puts a trainee on an action. Result stays nil until the
// trainee is assessed.
type Enrolment struct {
	Trainee    Trainee
	WorkStatus string // "condição perante o trabalho", as SIGO's list names it
	Result     *Result
}

// Result is a trainee's assessment.
type Result struct {
	Passed       bool              // "concluiu com aproveitamento"
	Grade        string            // final grade, when the course is graded as a whole
	ModuleGrades map[string]string // grade by Module.Name, when graded per module
}
