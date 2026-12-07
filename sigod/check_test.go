package main

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"

	"github.com/septagon-oss/sigo/sigod/internal/fake"
)

func TestCheckFindsTheFakeAsRecorded(t *testing.T) {
	f, err := fake.New("u", "p")
	if err != nil {
		t.Fatal(err)
	}
	f.Rows["Módulos"] = [][]string{{"UFCD01", "Módulo", "345", "Quantitativa", "07:00", "Sim"}}
	srv := httptest.NewServer(f)
	defer srv.Close()
	t.Setenv("SIGO_USER", "u")
	t.Setenv("SIGO_PASSWORD", "p")
	if err := check(context.Background(), slog.New(slog.DiscardHandler), []string{"-sigo", srv.URL}); err != nil {
		t.Fatal(err)
	}
	for _, k := range f.Clicks() {
		if k.Control == "form_excel:ihUpload" {
			t.Fatal("check clicked Gravar")
		}
	}
}
