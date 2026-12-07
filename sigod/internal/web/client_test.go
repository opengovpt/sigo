package web_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	"github.com/septagon-oss/sigo/sigod/internal/fake"
	"github.com/septagon-oss/sigo/sigod/internal/web"
)

const user, password = "utilizador-teste", "senha-de-teste"

func setup(t *testing.T) (*fake.SIGO, *web.Client, *bytes.Buffer) {
	t.Helper()
	f, err := fake.New(user, password)
	if err != nil {
		t.Fatal(err)
	}
	f.Rows["Módulos"] = [][]string{
		{"UFCD01", "Deveres de identificação", "345", "Quantitativa", "07:00", "Sim"},
		{"UFCD02", "Comunicação de operações", "345", "Quantitativa", "03:30", "Não"},
	}
	f.Rows["Formandos e Inscrições"] = [][]string{{"1000001", "123456789", "Ana Exemplo Teste", "00000000", "14-03-1990"}}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	var log bytes.Buffer
	c, err := web.New(srv.URL, user, password, slog.New(slog.NewTextHandler(&log, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	return f, c, &log
}

func TestSearchesReadTheirTables(t *testing.T) {
	f, c, log := setup(t)
	ctx := context.Background()
	tb, _, err := c.Search(ctx, "Módulos", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(tb.Rows) != 2 || tb.Columns[0].Header != "Código" || tb.Rows[1][0] != "UFCD02" {
		t.Fatalf("modules: %+v", tb)
	}
	tb, _, err = c.Search(ctx, "Formandos e Inscrições", map[string]string{"form1:tfNif": "123456789"})
	if err != nil || len(tb.Rows) != 1 {
		t.Fatalf("a trainee by NIF: %v %+v", err, tb)
	}
	tb, msg, err := c.Search(ctx, "Formandos e Inscrições", map[string]string{"form1:tfNif": "999999990"})
	if err != nil || len(tb.Rows) != 0 || msg == "" {
		t.Fatalf("no trainee: %v %+v %q", err, tb, msg)
	}
	if _, _, err := c.Search(ctx, "Módulos", map[string]string{"form1:tfNaoExiste": "x"}); err == nil {
		t.Error("a filter SIGO's screen does not have was sent")
	}
	if err := c.SignOut(ctx); err != nil {
		t.Fatal(err)
	}
	read := regexp.MustCompile(`^(form1:ihEntrar|(form_menu|form1):Pf_menu:LINK\d+|form1:(ihPesquisar|ihFiltrar)|(form_header|form1):Pf_header:linkSair)$`)
	for _, k := range f.Clicks() {
		if !read.MatchString(k.Control) {
			t.Errorf("SIGO received a click on %q", k.Control)
		}
	}
	for _, secret := range []string{password, user, "123456789", "jsessionid", "JSESSIONID"} {
		if strings.Contains(log.String(), secret) {
			t.Errorf("the log holds %q", secret)
		}
	}
}

func TestSignsInAgainWhenSIGOEndsTheSession(t *testing.T) {
	f, c, _ := setup(t)
	ctx := context.Background()
	if _, _, err := c.Search(ctx, "Módulos", nil); err != nil {
		t.Fatal(err)
	}
	f.EndSessions()
	if _, _, err := c.Search(ctx, "Cursos", nil); err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, k := range f.Clicks() {
		if k.Control == "form1:ihEntrar" {
			n++
		}
	}
	if n != 2 {
		t.Fatalf("signed in %d times, want 2", n)
	}
}

func TestAWrongPasswordIsReportedWithoutIt(t *testing.T) {
	f, _, _ := setup(t)
	srv := httptest.NewServer(f)
	defer srv.Close()
	c, _ := web.New(srv.URL, user, "uma-senha-errada", nil)
	_, _, err := c.Search(context.Background(), "Módulos", nil)
	if !errors.Is(err, web.ErrSignIn) || strings.Contains(err.Error(), "uma-senha-errada") {
		t.Fatalf("got %v", err)
	}
}

func TestImportSendsTheFileThroughGravar(t *testing.T) {
	f, c, _ := setup(t)
	ans, err := c.Import(context.Background(), "Módulos", "modulos.xlsx", []byte("PK conteúdo"))
	if err != nil {
		t.Fatal(err)
	}
	im := f.Imports()
	if len(im) != 1 || im[0].Screen != "Módulos" || string(im[0].Data) != "PK conteúdo" || ans.Message == "" || ans.Question {
		t.Fatalf("imports %+v, answer %+v", im, ans)
	}
}

func TestTheFakeIsBuiltFromTheRecordedScreens(t *testing.T) {
	shapes, err := fake.Shapes()
	if err != nil {
		t.Fatal(err)
	}
	for screen, s := range web.Searches {
		sh, ok := shapes[screen]
		if !ok {
			t.Errorf("no recorded shape for %s", screen)
			continue
		}
		found := false
		for _, f := range sh.Forms {
			for _, c := range f.Controls {
				found = found || c == "link "+s.Control
			}
		}
		if !found {
			t.Errorf("%s: the recorded screen has no %s", screen, s.Control)
		}
	}
}
