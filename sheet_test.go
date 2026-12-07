package sigo

import (
	"bytes"
	"encoding/csv"
	"slices"
	"strings"
	"testing"
)

// The order below is the order of the published SIGO walkthroughs for
// "Outra Formação Profissional": course and modules, action, then for each
// trainee search, record, enrolment and training plan, then certification.
const wantText = `Curso e módulos (existem antes da ação)
  Curso             Segurança e saúde no trabalho
  Área de formação  862 Segurança e higiene no trabalho
  Módulo 1          Riscos profissionais — 12,5 h
  Módulo 2          Equipamentos de proteção — 12,5 h
  Duração total     25 h

Ação: Ações de formação › Adicionar ação › Outra Formação Profissional
  Área de formação         862 Segurança e higiene no trabalho
  Curso                    Segurança e saúde no trabalho
  Data de início           02/03/2026
  Data de fim              13/03/2026
  Regime de funcionamento  Pós-laboral
  Depois                   Gravar; Estados › Submeter

Formando 1 (Ana Maria Costa Pereira): Formandos e inscrições › Pesquisar
  Nº de identificação civil  12345678
  NIF (se não o encontrar)   212345672
  Depois                     Pesquisar, um campo de cada vez; se não existir, Adicionar Formando

Formando 1 (Ana Maria Costa Pereira): Adicionar Formando (ou Editar Formando)
  Nome completo       Ana Maria Costa Pereira
  Data de nascimento  17/05/1990
  Naturalidade        Guimarães
  Tipo de documento   Cartão de Cidadão
  Nº do documento     12345678 9 ZY3
  Válido até          31/01/2030
  NIF                 212345672
  Código postal       4700-123
  Escolaridade        12.º ano
  Depois              validar; Gravar

Formando 1 (Ana Maria Costa Pereira): Inscrições › + Nova inscrição › Outra Formação Profissional
  Data de início               02/03/2026
  Condição perante o trabalho  Empregado por conta de outrem
  Depois                       Gravar

Formando 1 (Ana Maria Costa Pereira): Plano de formação › Selecionar Ação de Formação
  Cod. Administrativo  4521
  Horas                Selecionar tudo (25 h)
  Depois               Gravar

Formando 1 (Ana Maria Costa Pereira): Ação › Formandos › Certificação
  Classificação — Riscos profissionais      16
  Classificação — Equipamentos de proteção  17
  Aproveitamento                            Sim
  Depois                                    Gravar; Finalizar; confirmar a emissão do certificado

Ação: Estados
  Depois  Concluir
`

func TestEntrySheetText(t *testing.T) {
	a := action()
	a.Code = "4521"
	a.Enrolments = a.Enrolments[:1]
	s, err := EntrySheet(a)
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteText(&b, s); err != nil {
		t.Fatal(err)
	}
	if b.String() != wantText {
		t.Errorf("got\n%s\nwant\n%s", b.String(), wantText)
	}
}

func TestEntrySheetCSV(t *testing.T) {
	s, err := EntrySheet(action())
	if err != nil {
		t.Fatal(err)
	}
	var b bytes.Buffer
	if err := WriteCSV(&b, s); err != nil {
		t.Fatal(err)
	}
	rows, err := csv.NewReader(&b).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(rows[0], []string{"Ecrã", "Campo", "Valor"}) || len(rows) != len(s)+1 {
		t.Fatalf("header %v and %d rows for %d entries", rows[0], len(rows), len(s))
	}
	for i, e := range s {
		if got := rows[i+1]; !slices.Equal(got, []string{e.Screen, e.Field, e.Value}) {
			t.Errorf("row %d = %v, want %v", i+1, got, e)
		}
	}
}

func TestEntrySheetWaitsForEveryResultBeforeConcluding(t *testing.T) {
	a := action() // the second trainee is not assessed yet
	s, err := EntrySheet(a)
	if err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	WriteText(&text, s)
	if strings.Contains(text.String(), "Concluir") {
		t.Error("the sheet says to conclude the action before every trainee is assessed")
	}
	if !strings.Contains(text.String(), "(o código que o SIGO atribuiu ao gravar a ação)") {
		t.Error("without a código administrativo the sheet must say where to find it")
	}
	if !strings.Contains(text.String(), "  Nº de identificação  X1234567\n") {
		t.Error("a passport holder is searched by identification number")
	}
}

func TestEntrySheetRefusesAnInvalidAction(t *testing.T) {
	a := action()
	a.Enrolments[1].Trainee.PostalCode = "1000"
	s, err := EntrySheet(a)
	if s != nil {
		t.Error("a sheet came back for an invalid action")
	}
	if got := fields(t, err); !slices.Equal(got, []string{"Enrolments[1].Trainee.PostalCode"}) {
		t.Errorf("problems on %v", got)
	}
}
