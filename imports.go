package sigo

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/septagon-oss/sigo/internal/xlsx"
)

// SIGO imports an Excel file on four screens, each from its own template ("formato XLSX" in the screen's import
// box): Módulos, Cursos, Ações de Formação and Formandos e Inscrições. WriteModules, WriteCourses, WriteActions
// and WriteTrainees write those files, with the template's sheets and headers in the template's order and one
// row per record. They check every row first and write nothing when a row is wrong: their error is then
// Problems, naming each field, such as "Trainees[2].NIF".
//
// The templates' notes give each column's rules: dates as yyyy/MM/dd, codes from the lists in lists.go and
// lists_gen.go, the lengths. Every cell is written as text.

// ImportModule is a row of the Módulos import (Tipo Linha CMOFP): a module of the entity's own courses.
type ImportModule struct {
	Code        string // up to 8 characters, no spaces
	Area        string // CNAEF area code (Portaria 256/2005), such as "345"
	Name        string // up to 150 characters
	Active      bool
	Assessment  string // a code of Assessments
	Minutes     int    // the module's duration
	Description string // up to 500 characters; optional
}

// ImportCourse is a row of the Cursos import (Tipo Linha CCOFP): a course of "Outra Formação Profissional".
type ImportCourse struct {
	Code           string // up to 8 characters, no spaces
	Area           string // CNAEF area code
	Name           string // up to 150 characters
	Active         bool
	Scale          string   // a code of Scales
	FinalGrade     bool     // "Exige Nota Final"
	FullValidation bool     // "Exige Validação Curricular Completa"
	Objectives     string   // up to 1000 characters; optional
	Modules        []string // the codes of its modules, in order
}

// ImportAction is a row of the Ações de Formação import, sheet OFP (Tipo Linha CAOFP): an action of one of the
// entity's active OFP courses.
type ImportAction struct {
	Start, End time.Time
	Course     string   // the code of an active OFP course of the entity
	Regime     string   // a code of Regimes
	Plan       []string // module codes in order; may differ from the course's modules
	Funding    string   // a code of Funding; empty when the action is not funded
	// Venue is the entity where the training takes place, when it is not the training entity's own; its
	// address is then required.
	Venue                        string
	PostalCode, Street, Locality string
}

// ImportTrainee is a row of the Formandos e Inscrições import (Tipo Linha CFORM): a person SIGO does not know yet.
type ImportTrainee struct {
	Name      string // full name, up to 100 characters
	BirthDate time.Time
	Sex       string // a code of Sexes
	Document  string // a code of DocumentTypes
	// DocumentNumber is the document's number. For a Cartão de Cidadão it is the 12-character document
	// number ("12345678 9 ZW4"): the import takes its first eight digits and its last four characters apart.
	DocumentNumber     string
	DocumentSubtype    string // a code of DocumentSubtypes; for an Autorização de Residência only
	DocumentValidUntil time.Time
	IssuedBy           string // a code of Issuers; for a military card or a residence permit only
	IssuedOn           time.Time
	NIF, NISS          string // optional; the NIF is checked when present
	Nationality        string // a code of Countries; "XX" with OtherNationality
	OtherNationality   string
	Origin             string // a code of Countries; "XX" with OtherOrigin
	OtherOrigin        string
	Birthplace         string // a code of Concelhos; required when Origin is "PT"
	Phone, Email       string
	GuardianSIGO       string // the SIGO number of a minor's guardian
	GuardianSchooling  string // a name of Schooling, for a minor's guardian
	PostalCode         string // 0000-000; optional, with Street and Locality
	Street, Locality   string
}

type sheet struct {
	name   string
	header []string
}

var (
	modulesBook = []sheet{{"CMOFP", []string{"Tipo Linha", "Código", "Código Área Formação", "Designação", "Ativo", "Tipo Avaliação", "Minutos", "Descrição"}}}
	coursesBook = []sheet{{"CCOFP", []string{"Tipo Linha", "Código", "Código Área Formação", "Designação", "Ativo", "Escala Avaliação", "Exige Nota Final", "Exige Validação Curricular Completa", "Objectivos", "Lista Modulos"}}}
	actionsBook = []sheet{
		{"EFA", []string{"Tipo Linha", "Qualificação", "Código Saída Profissional", "Tipologia", "Data de Início", "Data de Fim", "Número formandos previstos", "Percentagem formandos provenientes de Centros NO", "Regime de Funcionamento", "Sistema de Financiamento", "Entidade Promotora", "Competências Base Opcional", "Competências Bolsa", "Competências Tecnológica Flexível", "Minutos FPCT", "Entidade onde decorre a formação", "Morada-Cp4", "Morada-Cp3", "Morada-Endereço", "Morada-Localidade"}},
		{"FM", []string{"Tipo Linha", "Qualificação", "Data de Início", "Data de Fim", "Regime de Funcionamento", "Sistema de Financiamento", "Número formandos previstos", "Entidade Promotora", "Competências Base", "Competências Tecnológica", "Entidade onde decorre a formação", "Morada-Cp4", "Morada-Cp3", "Morada-Endereço", "Morada-Localidade"}},
		{"OFP", []string{"Tipo Linha", "Qualificação", "Data de Início", "Data de Fim", "Curso", "Regime de Funcionamento", "Plano Formação", "Sistema de Financiamento", "Entidade onde decorre a formação", "Morada-Cp4", "Morada-Cp3", "Morada-Endereço", "Morada-Localidade"}},
		{"FCB", []string{"Tipo Linha", "Qualificação", "Data de Início", "Data de Fim", "Regime de Funcionamento", "Número formandos previstos", "Entidade Promotora", "Plano Formação", "Reforço de Aprendizagem"}},
		{"PFOL", []string{"Tipo Linha", "Qualificação", "Data de Início", "Data de Fim", "Tipologia", "Número formandos previstos", "Regime de Funcionamento", "Sistema Financiamento", "Entidade Promotora"}},
	}
	traineesBook = []sheet{{"CFORM", []string{"Tipo Linha", "Nome", "Data Nascimento", "Sexo", "Tipo Doc Identificação", "Sub Tipo Doc Identificação", "Número Doc Identificacão", "check Digit Cartão Cidadão", "Data Validade Doc Identificação", "Doc Identificação Emitido Por", "Doc Data Emissão", "BI Militar Vitalício", "Nif", "Niss", "Código País Nacionalidade", "Outro País Nacionalidade", "Código País Origem", "Código Distrito Naturalidade", "Código Concelho Naturalidade", "Outro País Origem", "Outra Naturalidade", "Telefone", "Telefone 2", "email", "Número SIGO Encarregado Educação", "Habilitações Literárias EE", "Morada-Cp4", "Morada-Cp3", "Morada-Endereço", "Morada-Localidade"}}}
)

// Sheet is a sheet of an import file and its header row.
type Sheet struct {
	Name   string
	Header []string
}

// Templates returns the sheets of each import file, by the screen whose import box takes it: as SIGO's own
// templates hold them. sigod check compares them with SIGO's templates every night.
func Templates() map[string][]Sheet {
	out := map[string][]Sheet{}
	for screen, book := range map[string][]sheet{"Módulos": modulesBook, "Cursos": coursesBook, "Ações de Formação": actionsBook, "Formandos e Inscrições": traineesBook} {
		for _, s := range book {
			out[screen] = append(out[screen], Sheet{s.name, append([]string(nil), s.header...)})
		}
	}
	return out
}

// WriteModules writes the import file of the screen Módulos.
func WriteModules(w io.Writer, rows []ImportModule) error {
	var c checker
	var cells [][]string
	for i, m := range rows {
		f := fmt.Sprintf("Modules[%d].", i)
		c.code(f+"Code", m.Code, 8)
		c.area(f+"Area", m.Area)
		c.length(f+"Name", m.Name, 150, true)
		c.in(f+"Assessment", m.Assessment, Assessments, true)
		if m.Minutes <= 0 {
			c.add(f+"Minutes", "must be more than zero")
		}
		c.length(f+"Description", m.Description, 500, false)
		cells = append(cells, []string{"CMOFP", m.Code, trimArea(m.Area), m.Name, yesNo(m.Active), m.Assessment, strconv.Itoa(m.Minutes), m.Description})
	}
	return write(w, &c, modulesBook, "CMOFP", cells)
}

// WriteCourses writes the import file of the screen Cursos.
func WriteCourses(w io.Writer, rows []ImportCourse) error {
	var c checker
	var cells [][]string
	for i, k := range rows {
		f := fmt.Sprintf("Courses[%d].", i)
		c.code(f+"Code", k.Code, 8)
		c.area(f+"Area", k.Area)
		c.length(f+"Name", k.Name, 150, true)
		c.in(f+"Scale", k.Scale, Scales, true)
		c.length(f+"Objectives", k.Objectives, 1000, false)
		c.plan(f+"Modules", k.Modules)
		cells = append(cells, []string{"CCOFP", k.Code, trimArea(k.Area), k.Name, yesNo(k.Active), k.Scale, yesNo(k.FinalGrade), yesNo(k.FullValidation), k.Objectives, plan(k.Modules)})
	}
	return write(w, &c, coursesBook, "CCOFP", cells)
}

// WriteActions writes the import file of the screen Ações de Formação, its actions in the sheet OFP.
func WriteActions(w io.Writer, rows []ImportAction) error {
	var c checker
	var cells [][]string
	for i, a := range rows {
		f := fmt.Sprintf("Actions[%d].", i)
		if c.date(f+"Start", a.Start) && c.date(f+"End", a.End) && a.End.Before(a.Start) {
			c.add(f+"End", "is before the start")
		}
		c.code(f+"Course", a.Course, 8)
		c.in(f+"Regime", a.Regime, Regimes, true)
		c.plan(f+"Plan", a.Plan)
		c.in(f+"Funding", a.Funding, Funding, false)
		cp4, cp3 := c.address(f, a.Venue != "", a.PostalCode, a.Street, a.Locality)
		cells = append(cells, []string{"CAOFP", "P", yyyymmdd(a.Start), yyyymmdd(a.End), a.Course, a.Regime, plan(a.Plan), a.Funding, a.Venue, cp4, cp3, a.Street, a.Locality})
	}
	return write(w, &c, actionsBook, "OFP", cells)
}

// WriteTrainees writes the import file of the screen Formandos e Inscrições.
func WriteTrainees(w io.Writer, rows []ImportTrainee) error {
	var c checker
	var cells [][]string
	for i, t := range rows {
		f := fmt.Sprintf("Trainees[%d].", i)
		if c.length(f+"Name", t.Name, 100, true) && !ValidFullName(t.Name) {
			c.add(f+"Name", "is not a full name")
		}
		c.date(f+"BirthDate", t.BirthDate)
		c.in(f+"Sex", t.Sex, Sexes, true)
		c.in(f+"Document", t.Document, DocumentTypes, true)
		number, check := strings.TrimSpace(t.DocumentNumber), ""
		switch t.Document {
		case "C":
			if n := normalCC(number); len(n) == 12 {
				if !ValidCC(n) {
					c.add(f+"DocumentNumber", "is not a valid Cartão de Cidadão number")
				}
				number, check = n[:8], n[8:]
			} else if len(n) > 8 || strings.Trim(n, "0123456789") != "" || n == "" {
				c.add(f+"DocumentNumber", "must be a civil identification number of up to 8 digits, or a Cartão de Cidadão number")
			}
		case "A":
			c.in(f+"DocumentSubtype", t.DocumentSubtype, DocumentSubtypes, true)
		}
		if t.Document != "A" && t.DocumentSubtype != "" {
			c.add(f+"DocumentSubtype", "is for an Autorização de Residência only")
		}
		if t.Document == "M" || t.Document == "A" {
			c.in(f+"IssuedBy", t.IssuedBy, Issuers, false)
		} else if t.IssuedBy != "" {
			c.add(f+"IssuedBy", "is for a military card or a residence permit only")
		}
		if t.Document != "C" {
			c.text(f+"DocumentNumber", number)
		}
		if t.NIF != "" && !ValidNIF(t.NIF) {
			c.add(f+"NIF", "is not a valid NIF")
		}
		c.country(f+"Nationality", t.Nationality, t.OtherNationality)
		c.country(f+"Origin", t.Origin, t.OtherOrigin)
		district, concelho := "", ""
		switch {
		case t.Origin == "PT" && t.Birthplace == "":
			c.add(f+"Birthplace", "required for a person born in Portugal")
		case t.Origin == "PT":
			if c.in(f+"Birthplace", t.Birthplace, Concelhos, true) {
				district, concelho = t.Birthplace[:2], t.Birthplace[2:]
			}
		case t.Birthplace != "":
			c.add(f+"Birthplace", "is for a person born in Portugal only")
		}
		if t.GuardianSchooling != "" {
			c.in(f+"GuardianSchooling", t.GuardianSchooling, Schooling, true)
		}
		cp4, cp3 := c.address(f, false, t.PostalCode, t.Street, t.Locality)
		cells = append(cells, []string{"CFORM", t.Name, yyyymmdd(t.BirthDate), t.Sex, t.Document, t.DocumentSubtype, number, check,
			yyyymmdd(t.DocumentValidUntil), t.IssuedBy, yyyymmdd(t.IssuedOn), "", t.NIF, t.NISS, t.Nationality, t.OtherNationality,
			t.Origin, district, concelho, t.OtherOrigin, "", t.Phone, "", t.Email, t.GuardianSIGO, t.GuardianSchooling,
			cp4, cp3, t.Street, t.Locality})
	}
	return write(w, &c, traineesBook, "CFORM", cells)
}

// write puts the rows in the named sheet of the book, after its header, once the checker found nothing.
func write(w io.Writer, c *checker, book []sheet, into string, rows [][]string) error {
	if len(rows) == 0 {
		c.add("rows", "none to import")
	}
	if err := c.err(); err != nil {
		return err
	}
	var sheets []xlsx.Sheet
	for _, s := range book {
		x := xlsx.Sheet{Name: s.name, Rows: [][]string{s.header}}
		if s.name == into {
			x.Rows = append(x.Rows, rows...)
		}
		sheets = append(sheets, x)
	}
	var b bytes.Buffer
	if err := xlsx.Write(&b, sheets...); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}

func (c *checker) length(field, v string, max int, required bool) bool {
	if required && !c.text(field, v) {
		return false
	}
	if n := utf8.RuneCountInString(v); n > max {
		c.add(field, "has %d characters, more than %d", n, max)
		return false
	}
	return true
}

// code checks a code the entity chooses: present, short, without spaces.
func (c *checker) code(field, v string, max int) {
	if c.length(field, v, max, true) && strings.ContainsAny(v, " \t") {
		c.add(field, "must not contain spaces")
	}
}

func (c *checker) in(field, v string, list []Code, required bool) bool {
	if v == "" {
		if required {
			c.add(field, "required")
		}
		return !required
	}
	if _, ok := Find(list, v); !ok {
		c.add(field, "%q is not in SIGO's list", v)
		return false
	}
	return true
}

func (c *checker) area(field, v string) {
	if !c.text(field, v) {
		return
	}
	if _, ok := AreaName(fmt.Sprintf("%03s", trimArea(v))); !ok {
		c.add(field, "%q is not a CNAEF area", v)
	}
}

func (c *checker) plan(field string, codes []string) {
	if len(codes) == 0 {
		c.add(field, "required")
	}
	for i, m := range codes {
		c.code(fmt.Sprintf("%s[%d]", field, i), m, 8)
	}
}

func (c *checker) country(field, code, other string) {
	if c.in(field, code, Countries, true) && code == "XX" && strings.TrimSpace(other) == "" {
		c.add(field, "is XX (another country): name it")
	}
}

// address checks a postal address and splits its postal code into SIGO's two cells.
func (c *checker) address(f string, required bool, postal, street, locality string) (cp4, cp3 string) {
	if !required && postal == "" && street == "" && locality == "" {
		return "", ""
	}
	if c.text(f+"PostalCode", postal) && !ValidPostalCode(postal) {
		c.add(f+"PostalCode", "%q is not a postal code 0000-000", postal)
	}
	c.text(f+"Street", street)
	c.text(f+"Locality", locality)
	if len(postal) == 8 {
		return postal[:4], postal[5:]
	}
	return "", ""
}

func trimArea(a string) string {
	if t := strings.TrimLeft(strings.TrimSpace(a), "0"); t != "" {
		return t
	}
	return a
}

func yesNo(b bool) string {
	if b {
		return "S"
	}
	return "N"
}

func yyyymmdd(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.Format("2006/01/02")
}

// plan writes module codes as SIGO's list: (code|0);(code|1);….
func plan(codes []string) string {
	parts := make([]string, len(codes))
	for i, m := range codes {
		parts[i] = fmt.Sprintf("(%s|%d)", m, i)
	}
	return strings.Join(parts, ";")
}
