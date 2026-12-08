// Package sigo holds what a training entity sends SIGO, the Portuguese state system for training actions,
// trainees and their certificates: SIGO's code lists, its checks, and the Excel files it imports.
//
// SIGO has no public API. Its screens Módulos, Cursos, Ações de Formação and Formandos e Inscrições each
// import an Excel file made from SIGO's own template. WriteModules, WriteCourses, WriteActions and
// WriteTrainees write those files, with the template's sheets and headers, one row per record and every
// cell as text. They check every row against SIGO's rules and lists first, and write nothing when a row is
// wrong: their error is then Problems, naming each field, such as "Trainees[2].NIF". Dates use only their
// year, month and day. Enrolments and results cannot be imported: a person types them in SIGO.
//
// The package uses only the standard library and never contacts SIGO; the service sigod, in the same
// repository, does.
package sigo

// Code is one value of a SIGO list: what an import file holds, and the name SIGO shows.
type Code struct {
	Code string `json:"code"`
	Name string `json:"name"`
}

// Find returns the entry of list whose code is code.
func Find(list []Code, code string) (Code, bool) {
	for _, c := range list {
		if c.Code == code {
			return c, true
		}
	}
	return Code{}, false
}

// The short lists SIGO's import templates state in their column notes and its screens offer.
var (
	// DocumentTypes are the identity documents of a trainee (Tipo Doc Identificação).
	DocumentTypes = []Code{{"C", "Identificação Civil"}, {"P", "Passaporte"}, {"A", "Autorização de Residência"}, {"M", "Militar"}}
	// Sexes are a trainee's sex as SIGO records it.
	Sexes = []Code{{"F", "Feminino"}, {"M", "Masculino"}}
	// Regimes are an action's schedule (Regime de Funcionamento).
	Regimes = []Code{{"D", "Diurno"}, {"P", "Pós-laboral"}, {"M", "Misto"}}
	// Assessments are how a module is assessed (Tipo Avaliação).
	Assessments = []Code{{"QT", "Quantitativa"}, {"QL", "Qualitativa"}, {"SA", "Sem Avaliação"}}
	// Scales are a course's grading scale (Escala Avaliação).
	Scales = []Code{{"0..20", "Escala 0..20"}, {"0..5", "Escala 0..5"}, {"0..100", "Escala 0..100"}}
)
