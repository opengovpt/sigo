package main

import (
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"

	"github.com/septagon-oss/sigo"
)

// Module is one of the entity's modules, as the screen Módulos lists it.
type Module struct {
	Code       string `json:"code"`
	Name       string `json:"name"`
	Area       string `json:"area" doc:"The CNAEF area, three digits."`
	Assessment string `json:"assessment" doc:"SA (Sem Avaliação), QL (Qualitativa) or QT (Quantitativa)."`
	Minutes    int    `json:"minutes"`
	Active     bool   `json:"active"`
}

// Course is one of the entity's courses, as the screen Cursos lists it.
type Course struct {
	Code            string   `json:"code"`
	Name            string   `json:"name"`
	Area            string   `json:"area" doc:"The CNAEF area, three digits."`
	Modules         []string `json:"modules" doc:"Its modules' codes, in order."`
	Minutes         int      `json:"minutes"`
	InactiveModules int      `json:"inactiveModules"`
	FinalGrade      bool     `json:"finalGrade" doc:"Whether the course needs a final grade (Exige Nota Final)."`
	Active          bool     `json:"active"`
}

// Action is a training action, as the screen Ações de Formação lists it.
type Action struct {
	Code      string `json:"code" doc:"SIGO's administrative code (Cód. Admin.)."`
	Entity    string `json:"entity" doc:"The training entity (Entidade Formadora)."`
	Promoter  string `json:"promoter" doc:"The promoting entity (Entidade Promotora)."`
	Start     string `json:"start" doc:"The first day, 2006-01-02."`
	End       string `json:"end" doc:"The last day, 2006-01-02."`
	Plan      string `json:"plan" doc:"The training plan, as SIGO names it."`
	State     string `json:"state" doc:"Such as Em funcionamento, Concluída or Cancelada."`
	StateDate string `json:"stateDate,omitempty" doc:"The day the action took its state, 2006-01-02."`
}

// Trainee is a person SIGO knows as the entity's trainee, as the screen Formandos e Inscrições lists them.
type Trainee struct {
	SIGO      string `json:"sigo" doc:"The person's SIGO number."`
	NIF       string `json:"nif"`
	Name      string `json:"name"`
	Document  string `json:"document" doc:"The identity document's number (Nº Ident.)."`
	BirthDate string `json:"birthDate" doc:"2006-01-02, when SIGO writes it as a date."`
}

// Enrolment is a person's enrolment in an action, as the screen Gestão de Inscrições lists it.
type Enrolment struct {
	SIGO         string `json:"sigo" doc:"The person's SIGO number."`
	Name         string `json:"name"`
	Document     string `json:"document" doc:"The identity document's number (Nº Ident.)."`
	Action       string `json:"action" doc:"The action's administrative code."`
	Date         string `json:"date" doc:"The day of the enrolment, 2006-01-02, when SIGO writes it as a date."`
	Plan         string `json:"plan"`
	SchoolStatus string `json:"schoolStatus" doc:"Estado Escolar, as SIGO writes it."`
	WorkStatus   string `json:"workStatus" doc:"Estado Profissional, as SIGO writes it."`
}

// Page is what every list carries besides its items.
type Page struct {
	Partial bool   `json:"partial,omitempty" doc:"SIGO may not have shown every result: narrow the filters."`
	Message string `json:"message,omitempty" doc:"What SIGO said about this search, when it said something new."`
}

type (
	modulesOut struct {
		Body struct {
			Modules []Module `json:"modules"`
			Page
		}
	}
	coursesOut struct {
		Body struct {
			Courses []Course `json:"courses"`
			Page
		}
	}
	actionsOut struct {
		Body struct {
			Actions []Action `json:"actions"`
			Page
		}
	}
	traineesOut struct {
		Body struct {
			Trainees []Trainee `json:"trainees"`
			Page
		}
	}
	enrolmentsOut struct {
		Body struct {
			Enrolments []Enrolment `json:"enrolments"`
			Page
		}
	}
	listOut struct {
		Body struct {
			Codes []sigo.Code `json:"codes"`
		}
	}
)

type noInput struct{}

type actionsIn struct {
	Code string `query:"code" json:"code,omitempty" doc:"The action's administrative code."`
	From string `query:"from" json:"from,omitempty" format:"date" doc:"Actions starting on or after this day, 2006-01-02."`
	To   string `query:"to" json:"to,omitempty" format:"date" doc:"Actions starting on or before this day, 2006-01-02."`
}

type traineesIn struct {
	SIGO      string `query:"sigo" json:"sigo,omitempty" pattern:"^[0-9]+$" doc:"The person's SIGO number."`
	NIF       string `query:"nif" json:"nif,omitempty" pattern:"^[0-9]{9}$" doc:"The person's NIF."`
	Document  string `query:"document" json:"document,omitempty" doc:"The identity document's number."`
	Name      string `query:"name" json:"name,omitempty" minLength:"3" doc:"The name, or part of it."`
	BirthDate string `query:"birthDate" json:"birthDate,omitempty" format:"date" doc:"With another filter: the day of birth, 2006-01-02."`
}

type enrolmentsIn struct {
	SIGO     string `query:"sigo" json:"sigo,omitempty" pattern:"^[0-9]+$" doc:"The person's SIGO number."`
	Document string `query:"document" json:"document,omitempty" doc:"The identity document's number."`
	Name     string `query:"name" json:"name,omitempty" minLength:"3" doc:"The name, or part of it."`
	Action   string `query:"action" json:"action,omitempty" doc:"The action's administrative code."`
	From     string `query:"from" json:"from,omitempty" format:"date" doc:"Enrolled on or after this day, 2006-01-02."`
	To       string `query:"to" json:"to,omitempty" format:"date" doc:"Enrolled on or before this day, 2006-01-02."`
}

type listIn struct {
	Name string `path:"name" json:"name" enum:"areas,assessments,concelhos,countries,districts,documentSubtypes,documentTypes,funding,issuers,regimes,scales,schooling,sexes" doc:"Which of SIGO's lists."`
}

var lists = map[string]func() []sigo.Code{
	"areas":            sigo.Areas,
	"assessments":      func() []sigo.Code { return sigo.Assessments },
	"concelhos":        func() []sigo.Code { return sigo.Concelhos },
	"countries":        func() []sigo.Code { return sigo.Countries },
	"districts":        func() []sigo.Code { return sigo.Districts },
	"documentSubtypes": func() []sigo.Code { return sigo.DocumentSubtypes },
	"documentTypes":    func() []sigo.Code { return sigo.DocumentTypes },
	"funding":          func() []sigo.Code { return sigo.Funding },
	"issuers":          func() []sigo.Code { return sigo.Issuers },
	"regimes":          func() []sigo.Code { return sigo.Regimes },
	"scales":           func() []sigo.Code { return sigo.Scales },
	"schooling":        func() []sigo.Code { return sigo.Schooling },
	"sexes":            func() []sigo.Code { return sigo.Sexes },
}

func (s *service) reads() {
	tags := []string{"Read"}
	add(s, huma.Operation{OperationID: "list-modules", Method: http.MethodGet, Path: "/v1/modules", Tags: tags,
		Summary:     "List the entity's modules",
		Description: "Every module on SIGO's screen Módulos, active or not."},
		"sigo_modules", func(ctx context.Context, _ *noInput) (*modulesOut, error) {
			r, err := s.search(ctx, "Módulos", nil, "tcCodigo", "tcDesig", "tcAreasFormacao", "tcTipoAvaliacao", "tcDuracao", "tcActivo")
			if err != nil {
				return nil, err
			}
			out := &modulesOut{}
			for _, c := range r.rows {
				out.Body.Modules = append(out.Body.Modules, Module{c[0], c[1], c[2], assessment(c[3]), minutes(c[4]), c[5] == "true"})
			}
			out.Body.Page = r.page
			return out, nil
		})
	add(s, huma.Operation{OperationID: "list-courses", Method: http.MethodGet, Path: "/v1/courses", Tags: tags,
		Summary:     "List the entity's courses",
		Description: "Every course on SIGO's screen Cursos, with its modules' codes."},
		"sigo_courses", func(ctx context.Context, _ *noInput) (*coursesOut, error) {
			r, err := s.search(ctx, "Cursos", nil, "tcCodigo", "tcDesig", "tcAreasFormacao", "tcModulos", "tcDuracao", "tcModulosInactivos", "tcNotaFinal", "tcActivo")
			if err != nil {
				return nil, err
			}
			out := &coursesOut{}
			for _, c := range r.rows {
				var mods []string
				for _, m := range strings.Split(c[3], ",") {
					if m = strings.TrimSpace(m); m != "" {
						mods = append(mods, m)
					}
				}
				inactive, _ := strconv.Atoi(c[5])
				out.Body.Courses = append(out.Body.Courses, Course{c[0], c[1], c[2], mods, minutes(c[4]), inactive, c[6] == "true", c[7] == "true"})
			}
			out.Body.Page = r.page
			return out, nil
		})
	add(s, huma.Operation{OperationID: "list-actions", Method: http.MethodGet, Path: "/v1/actions", Tags: tags,
		Summary: "Find the entity's training actions",
		Description: "The actions on SIGO's screen Ações de Formação. SIGO shows at most about a hundred: " +
			"when partial is true, narrow the search by code or start dates."},
		"sigo_actions", func(ctx context.Context, in *actionsIn) (*actionsOut, error) {
			f, err := filters(map[string]string{"form1:tfCodAdministrativo": in.Code}, map[string]string{"form1:dtInicioDe": in.From, "form1:dtInicioA": in.To})
			if err != nil {
				return nil, err
			}
			r, err := s.search(ctx, "Ações de Formação", f, "tableColumn1", "tableColumn3", "tableColumn31", "tableColumnDtIni", "tableColumnDtFim", "tableColumn6", "tableColumn7")
			if err != nil {
				return nil, err
			}
			out := &actionsOut{}
			for _, c := range r.rows {
				a := Action{Code: c[0], Entity: c[1], Promoter: c[2], Start: day(c[3]), End: day(c[4]), Plan: c[5], State: c[6]}
				if d, state, ok := strings.Cut(c[6], " - "); ok && slashDay.MatchString(d) {
					a.StateDate, a.State = day(d), state
				}
				out.Body.Actions = append(out.Body.Actions, a)
			}
			out.Body.Page = r.page
			return out, nil
		})
	add(s, huma.Operation{OperationID: "find-trainees", Method: http.MethodGet, Path: "/v1/trainees", Tags: tags,
		Summary: "Find a trainee",
		Description: "The people SIGO's screen Formandos e Inscrições finds by SIGO number, NIF, document or name: " +
			"one of these is needed. An empty list means SIGO does not know the person as the entity's trainee."},
		"sigo_find_trainees", func(ctx context.Context, in *traineesIn) (*traineesOut, error) {
			f, err := filters(map[string]string{"form1:tfSigo": in.SIGO, "form1:tfNif": in.NIF, "form1:tfNDocumento": in.Document, "form1:tfNome": in.Name},
				map[string]string{"form1:dtNascimento": in.BirthDate})
			if err != nil {
				return nil, err
			}
			if !anyOf(f, "form1:tfSigo", "form1:tfNif", "form1:tfNDocumento", "form1:tfNome") {
				return nil, huma.Error400BadRequest("name a person: sigo, nif, document or name")
			}
			r, err := s.search(ctx, "Formandos e Inscrições", f, "tableColumn9", "tableColumn6", "tableColumn2", "tableColumn4", "tableColumn5")
			if err != nil {
				return nil, err
			}
			out := &traineesOut{}
			for _, c := range r.rows {
				out.Body.Trainees = append(out.Body.Trainees, Trainee{c[0], c[1], c[2], c[3], day(c[4])})
			}
			out.Body.Page = r.page
			return out, nil
		})
	add(s, huma.Operation{OperationID: "find-enrolments", Method: http.MethodGet, Path: "/v1/enrolments", Tags: tags,
		Summary: "Find enrolments",
		Description: "The enrolments SIGO's screen Gestão de Inscrições finds by person, action or enrolment dates: " +
			"one of sigo, document, name or action is needed."},
		"sigo_find_enrolments", func(ctx context.Context, in *enrolmentsIn) (*enrolmentsOut, error) {
			f, err := filters(map[string]string{"form1:tfNrSigo": in.SIGO, "form1:tfNDocumentoIdent": in.Document, "form1:tfNome": in.Name, "form1:tfCodAdmin": in.Action},
				map[string]string{"form1:dtIniInscricao": in.From, "form1:dtFimInscricao": in.To})
			if err != nil {
				return nil, err
			}
			if !anyOf(f, "form1:tfNrSigo", "form1:tfNDocumentoIdent", "form1:tfNome", "form1:tfCodAdmin") {
				return nil, huma.Error400BadRequest("name a person or an action: sigo, document, name or action")
			}
			r, err := s.search(ctx, "Gestão de Inscrições", f, "tableColumn1", "tableColumn3", "tableColumn9", "tableColumn2", "tableColumn4", "tableColumn45", "tableColumn5", "tableColumn7")
			if err != nil {
				return nil, err
			}
			out := &enrolmentsOut{}
			for _, c := range r.rows {
				out.Body.Enrolments = append(out.Body.Enrolments, Enrolment{c[0], c[1], c[2], c[3], day(c[4]), c[5], c[6], c[7]})
			}
			out.Body.Page = r.page
			return out, nil
		})
	add(s, huma.Operation{OperationID: "get-list", Method: http.MethodGet, Path: "/v1/lists/{name}", Tags: tags,
		Summary:     "Get one of SIGO's code lists",
		Description: "The codes SIGO's imports take, such as countries, concelhos or funding systems, with their names. Read from sigod, not from SIGO."},
		"sigo_list", func(ctx context.Context, in *listIn) (*listOut, error) {
			l, ok := lists[in.Name]
			if !ok {
				return nil, huma.Error404NotFound("no list " + in.Name)
			}
			out := &listOut{}
			out.Body.Codes = l()
			return out, nil
		})
}

type found struct {
	rows [][]string
	page Page
}

// search runs a screen's search and returns, for each row, the cells of the named columns, in that order.
func (s *service) search(ctx context.Context, screen string, filters map[string]string, columns ...string) (found, error) {
	r, err := s.sigo.Search(ctx, screen, filters)
	if err != nil {
		return found{}, err
	}
	idx := make([]int, len(columns))
	for i, id := range columns {
		idx[i] = -1
		for j, c := range r.Columns {
			if c.ID == id {
				idx[i] = j
			}
		}
		if idx[i] < 0 {
			return found{}, fmt.Errorf("SIGO's %s no longer shows the column %s", screen, id)
		}
	}
	out := found{page: Page{Partial: r.Partial, Message: r.Message}}
	for _, row := range r.Rows {
		cells := make([]string, len(columns))
		for i, j := range idx {
			cells[i] = row[j]
		}
		out.rows = append(out.rows, cells)
	}
	return out, nil
}

// filters joins text filters and date filters (2006-01-02, written for SIGO as 2006/01/02), leaving out
// the empty ones.
func filters(text, dates map[string]string) (map[string]string, error) {
	out := map[string]string{}
	for k, v := range text {
		if v = strings.TrimSpace(v); v != "" {
			out[k] = v
		}
	}
	for k, v := range dates {
		if v == "" {
			continue
		}
		t, err := time.Parse(time.DateOnly, v)
		if err != nil {
			return nil, huma.Error400BadRequest("a date is not a day written 2006-01-02")
		}
		out[k] = t.Format("2006/01/02")
	}
	return out, nil
}

// anyOf is whether the filters hold any of these fields, once blanks are left out.
func anyOf(f map[string]string, fields ...string) bool {
	for _, k := range fields {
		if f[k] != "" {
			return true
		}
	}
	return false
}

var slashDay = regexp.MustCompile(`^\d{4}/\d{2}/\d{2}$`)

// day writes SIGO's 2006/01/02 as 2006-01-02, and leaves anything else as it is.
func day(s string) string {
	if slashDay.MatchString(s) {
		return strings.ReplaceAll(s, "/", "-")
	}
	return s
}

// minutes reads SIGO's durations, h:mm.
func minutes(s string) int {
	h, m, ok := strings.Cut(s, ":")
	hh, err1 := strconv.Atoi(h)
	mm, err2 := strconv.Atoi(m)
	if !ok || err1 != nil || err2 != nil {
		return 0
	}
	return hh*60 + mm
}

func assessment(s string) string {
	for _, a := range sigo.Assessments {
		if strings.EqualFold(a.Name, s) {
			return a.Code
		}
	}
	return s
}
