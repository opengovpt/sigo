package sigo

import (
	"encoding/csv"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"time"
)

// Entry is one value a person types or one step they take on a SIGO
// screen. Labels are SIGO's own, in Portuguese.
type Entry struct {
	Screen string
	Field  string
	Value  string
}

// then is the Field of an Entry that names the buttons to press next.
const then = "Depois"

// EntrySheet lists, in the order SIGO's screens ask for them, the values a
// person types into SIGO to register the action, enrol each trainee and,
// once results exist, certify them. It returns Problems instead when the
// action does not validate, so that only checked values reach SIGO.
//
// The order follows the published walkthroughs of "Outra Formação
// Profissional"; SIGO may ask for fields not listed here.
func EntrySheet(a Action) ([]Entry, error) {
	if err := a.Validate(); err != nil {
		return nil, err
	}
	var s []Entry
	add := func(screen, field, value string) {
		if value != "" {
			s = append(s, Entry{screen, field, value})
		}
	}
	area, _ := AreaName(a.Area)
	area = a.Area + " " + area
	hours := formatHours(a.Hours())

	sc := "Curso e módulos (existem antes da ação)"
	add(sc, "Curso", a.Course)
	add(sc, "Área de formação", area)
	for i, m := range a.Modules {
		add(sc, fmt.Sprintf("Módulo %d", i+1), m.Name+" — "+formatHours(m.Hours))
	}
	add(sc, "Duração total", hours)

	sc = "Ação: Ações de formação › Adicionar ação › Outra Formação Profissional"
	add(sc, "Área de formação", area)
	add(sc, "Curso", a.Course)
	add(sc, "Data de início", formatDate(a.Start))
	add(sc, "Data de fim", formatDate(a.End))
	add(sc, "Regime de funcionamento", a.Regime)
	add(sc, then, "Gravar; Estados › Submeter")

	code := a.Code
	if code == "" {
		code = "(o código que o SIGO atribuiu ao gravar a ação)"
	}
	for i, en := range a.Enrolments {
		t := en.Trainee
		who := fmt.Sprintf("Formando %d (%s): ", i+1, t.FullName)

		sc = who + "Formandos e inscrições › Pesquisar"
		if t.IDType == Passport {
			add(sc, "Nº de identificação", civilNumber(t))
		} else {
			add(sc, "Nº de identificação civil", civilNumber(t))
		}
		if t.NIF != "" {
			add(sc, "NIF (se não o encontrar)", t.NIF)
		}
		add(sc, then, "Pesquisar, um campo de cada vez; se não existir, Adicionar Formando")

		sc = who + "Adicionar Formando (ou Editar Formando)"
		add(sc, "Nome completo", t.FullName)
		add(sc, "Data de nascimento", formatDate(t.BirthDate))
		add(sc, "Naturalidade", t.Birthplace)
		add(sc, "Tipo de documento", string(t.IDType))
		add(sc, "Nº do documento", strings.TrimSpace(t.IDNumber))
		add(sc, "Válido até", formatDate(t.IDValidUntil))
		add(sc, "NIF", t.NIF)
		add(sc, "Código postal", t.PostalCode)
		add(sc, "Morada", t.Address)
		add(sc, "Escolaridade", t.Schooling)
		add(sc, then, "validar; Gravar")

		sc = who + "Inscrições › + Nova inscrição › Outra Formação Profissional"
		add(sc, "Data de início", formatDate(a.Start))
		add(sc, "Condição perante o trabalho", en.WorkStatus)
		add(sc, then, "Gravar")

		sc = who + "Plano de formação › Selecionar Ação de Formação"
		add(sc, "Cod. Administrativo", code)
		add(sc, "Horas", "Selecionar tudo ("+hours+")")
		add(sc, then, "Gravar")
	}

	assessed := len(a.Enrolments) > 0
	for i, en := range a.Enrolments {
		r := en.Result
		if r == nil {
			assessed = false
			continue
		}
		sc = fmt.Sprintf("Formando %d (%s): Ação › Formandos › Certificação", i+1, en.Trainee.FullName)
		for _, m := range a.Modules {
			add(sc, "Classificação — "+m.Name, r.ModuleGrades[m.Name])
		}
		add(sc, "Nota final", r.Grade)
		if r.Passed {
			add(sc, "Aproveitamento", "Sim")
			add(sc, then, "Gravar; Finalizar; confirmar a emissão do certificado")
		} else {
			add(sc, "Aproveitamento", "Não")
			add(sc, then, "Gravar")
		}
	}
	if assessed {
		add("Ação: Estados", then, "Concluir")
	}
	return s, nil
}

// WriteCSV writes entries as UTF-8 CSV with the header Ecrã,Campo,Valor.
func WriteCSV(w io.Writer, entries []Entry) error {
	cw := csv.NewWriter(w)
	cw.Write([]string{"Ecrã", "Campo", "Valor"})
	for _, e := range entries {
		cw.Write([]string{e.Screen, e.Field, e.Value})
	}
	cw.Flush()
	return cw.Error()
}

// WriteText writes entries as plain text, one block per screen.
func WriteText(w io.Writer, entries []Entry) error {
	tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
	screen := ""
	for i, e := range entries {
		if e.Screen != screen {
			if i > 0 {
				fmt.Fprintln(tw)
			}
			screen = e.Screen
			fmt.Fprintf(tw, "%s\n", screen)
		}
		fmt.Fprintf(tw, "  %s\t%s\n", e.Field, e.Value)
	}
	return tw.Flush()
}

// formatDate writes a day as SIGO's screens take it, 2006/01/02.
func formatDate(t time.Time) string { return t.Format("2006/01/02") }

func formatHours(h float64) string {
	return strings.Replace(strconv.FormatFloat(h, 'f', -1, 64), ".", ",", 1) + " h"
}
