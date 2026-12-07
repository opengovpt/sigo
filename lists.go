package sigo

// Code is one value of a SIGO list: what an import file holds, and the name SIGO shows.
type Code struct {
	Code, Name string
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

// Find returns the entry of list whose code is code.
func Find(list []Code, code string) (Code, bool) {
	for _, c := range list {
		if c.Code == code {
			return c, true
		}
	}
	return Code{}, false
}
