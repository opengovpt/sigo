package web_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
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
		{"UFCD01", "Deveres de identificação", "345", "Quantitativa", "7:00", "true"},
		{"UFCD02", "Comunicação de operações", "345", "Quantitativa", "3:30", "false"},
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
	r, err := c.Search(ctx, "Módulos", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Rows) != 2 || r.Columns[0].Header != "Código" || r.Rows[1][0] != "UFCD02" || r.Rows[0][5] != "true" || r.Rows[1][5] != "false" || r.Message != "" || r.Partial {
		t.Fatalf("modules: %+v", r)
	}
	r, err = c.Search(ctx, "Formandos e Inscrições", map[string]string{"form1:tfNif": "123456789"})
	if err != nil || len(r.Rows) != 1 {
		t.Fatalf("a trainee by NIF: %v %+v", err, r)
	}
	r, err = c.Search(ctx, "Formandos e Inscrições", map[string]string{"form1:tfNif": "999999990"})
	if err != nil || len(r.Rows) != 0 || r.Message == "" {
		t.Fatalf("no trainee: %v %+v", err, r)
	}
	// SIGO keeps showing its last message; sigod reports it only when it is new.
	if r, err = c.Search(ctx, "Módulos", nil); err != nil || r.Message != "" {
		t.Fatalf("an old message reported again: %v %q", err, r.Message)
	}
	if _, err := c.Search(ctx, "Módulos", map[string]string{"form1:tfNaoExiste": "x"}); err == nil {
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

func TestSearchesReadEveryPage(t *testing.T) {
	f, c, _ := setup(t)
	ctx := context.Background()
	for i := range 250 {
		f.Rows["Cursos"] = append(f.Rows["Cursos"], []string{fmt.Sprintf("C%03d", i), "Curso", "345", "1", "07:00", "0", "Sim", "Sim"})
		f.Rows["Ações de Formação"] = append(f.Rows["Ações de Formação"], []string{fmt.Sprintf("A%03d", i)})
	}
	r, err := c.Search(ctx, "Cursos", nil)
	if err != nil || len(r.Rows) != 250 || r.Rows[249][0] != "C249" || r.Partial {
		t.Fatalf("courses: %v, %d rows, partial %v", err, len(r.Rows), r.Partial)
	}
	r, err = c.Search(ctx, "Ações de Formação", nil)
	if err != nil || len(r.Rows) != 110 || !r.Partial || r.Message == "" {
		t.Fatalf("actions: %v, %d rows, partial %v, %q", err, len(r.Rows), r.Partial, r.Message)
	}
	r, err = c.Search(ctx, "Cursos", nil)
	if err != nil || r.Partial {
		t.Fatalf("the actions' cut message, still showing, made the courses partial: %v", err)
	}
	r, err = c.Search(ctx, "Ações de Formação", map[string]string{"form1:tfCodAdministrativo": "A007"})
	if err != nil || len(r.Rows) != 1 || r.Partial {
		t.Fatalf("SIGO still shows the cut message, but a result smaller than the cut is whole: %v %+v", err, r)
	}
	r, err = c.Search(ctx, "Ações de Formação", nil)
	if err != nil || len(r.Rows) != 110 || !r.Partial || r.Message != "" {
		t.Fatalf("a second cut, under the same message: %v, %d rows, partial %v", err, len(r.Rows), r.Partial)
	}
}

func TestSignsInAgainWhenSIGOEndsTheSession(t *testing.T) {
	f, c, _ := setup(t)
	ctx := context.Background()
	if _, err := c.Search(ctx, "Módulos", nil); err != nil {
		t.Fatal(err)
	}
	f.EndSessions()
	if _, err := c.Search(ctx, "Cursos", nil); err != nil {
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
	_, err := c.Search(context.Background(), "Módulos", nil)
	if !errors.Is(err, web.ErrSignIn) || strings.Contains(err.Error(), "uma-senha-errada") {
		t.Fatalf("got %v", err)
	}
}

func TestImportSendsTheFileThroughGravar(t *testing.T) {
	f, c, _ := setup(t)
	ans, err := c.Import(context.Background(), "Módulos", "modulos.xlsx", []byte("PK conteúdo"), sha256.Sum256([]byte("PK conteúdo")))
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

// SIGO took an import only if it shows the import screen again, signed in: here its session ends as Gravar
// arrives, and the import must not count as sent.
func TestAnImportIsNotSentUnlessSIGOShowsItsScreenAgain(t *testing.T) {
	f, _, _ := setup(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/") {
			f.EndSessions()
		}
		f.ServeHTTP(w, r)
	}))
	defer srv.Close()
	c, _ := web.New(srv.URL, user, password, nil)
	_, err := c.Import(context.Background(), "Módulos", "modulos.xlsx", []byte("PK conteúdo"), sha256.Sum256([]byte("PK conteúdo")))
	if err == nil || len(f.Imports()) != 0 {
		t.Fatalf("got %v, with %d imports", err, len(f.Imports()))
	}
}
