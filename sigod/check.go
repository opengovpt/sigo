package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/septagon-oss/sigo"
	"github.com/septagon-oss/sigo/internal/xlsx"
	"github.com/septagon-oss/sigo/sigod/internal/fake"
	"github.com/septagon-oss/sigo/sigod/internal/web"
)

// checkSearches are the searches sigod check runs: the catalogue's with no filter, and the people's for SIGO
// number 0, which is no one's, so that no person's data is read.
var checkSearches = map[string]map[string]string{
	"Módulos":                nil,
	"Cursos":                 nil,
	"Ações de Formação":      nil,
	"Formandos e Inscrições": {"form1:tfSigo": "0"},
	"Gestão de Inscrições":   {"form1:tfNrSigo": "0"},
}

// check signs in to SIGO, opens each screen sigod uses and runs its search, and reports how each differs
// from the screens recorded in internal/fake/screens. It reads only; it prints no value SIGO shows.
func check(ctx context.Context, log *slog.Logger, args []string) error {
	fs := flag.NewFlagSet("check", flag.ExitOnError)
	base := fs.String("sigo", "https://www.sigo.pt", "SIGO's address")
	record := fs.String("record", "", "also write the screens' shapes to this folder, to update the recorded ones")
	fs.Parse(args)
	user, password, err := account()
	if err != nil {
		return err
	}
	recorded, err := fake.Shapes()
	if err != nil {
		return err
	}
	c, err := web.New(*base, user, password, log)
	if err != nil {
		return err
	}
	defer c.SignOut(context.WithoutCancel(ctx))
	var screens []string
	for s := range web.Screens {
		screens = append(screens, s)
	}
	slices.Sort(screens)
	changed := 0
	for _, screen := range screens {
		p, err := c.Open(ctx, screen)
		if err != nil {
			return fmt.Errorf("%s: %w", screen, err)
		}
		shape := p.Shape(screen)
		if *record != "" {
			b, _ := json.MarshalIndent(shape, "", "  ")
			if err := os.WriteFile(filepath.Join(*record, screen+".json"), append(b, '\n'), 0o644); err != nil {
				return err
			}
		}
		diff := recorded[screen].Diff(shape)
		t, err := c.Search(ctx, screen, checkSearches[screen])
		switch {
		case err != nil:
			diff = append(diff, "! the search failed: "+err.Error())
		default:
			want := tableColumns(recorded[screen], web.Searches[screen].Table)
			if got := columns(t.Columns); !slices.Equal(got, want) {
				diff = append(diff, fmt.Sprintf("! the search's columns are %q, recorded %q", got, want))
			}
			empty := 0
			for _, r := range t.Rows {
				if strings.Join(r, "") == "" {
					empty++
				}
			}
			if empty > 0 {
				diff = append(diff, fmt.Sprintf("! %d of %d rows read empty", empty, len(t.Rows)))
			}
			fmt.Printf("%s: the search shows %d rows%s\n", screen, len(t.Rows), map[bool]string{true: ", not all of them", false: ""}[t.Partial])
			if *record != "" {
				b, _ := json.MarshalIndent(c.Current().Shape(screen), "", "  ")
				if err := os.WriteFile(filepath.Join(*record, screen+".search.json"), append(b, '\n'), 0o644); err != nil {
					return err
				}
			}
		}
		if len(diff) == 0 {
			fmt.Printf("%s: as recorded\n", screen)
			continue
		}
		changed++
		fmt.Printf("%s: %d differences\n", screen, len(diff))
		for _, d := range diff {
			fmt.Println("  " + d)
		}
	}
	templates := sigo.Templates()
	var imports []string
	for s := range templates {
		imports = append(imports, s)
	}
	slices.Sort(imports)
	for _, screen := range imports {
		b, err := c.Template(ctx, screen)
		if err != nil {
			return fmt.Errorf("%s template: %w", screen, err)
		}
		diff, err := templateDiff(templates[screen], b)
		if err != nil {
			return fmt.Errorf("%s template: %w", screen, err)
		}
		if len(diff) == 0 {
			fmt.Printf("%s template: as the library writes it\n", screen)
			continue
		}
		changed++
		fmt.Printf("%s template: %d differences\n", screen, len(diff))
		for _, d := range diff {
			fmt.Println("  " + d)
		}
	}
	if changed > 0 {
		return errors.New(fmt.Sprint(changed, " screens or templates differ from what sigod expects"))
	}
	return nil
}

func columns(cols []web.Column) []string {
	var out []string
	for _, c := range cols {
		out = append(out, c.ID+" "+c.Header)
	}
	return out
}

func tableColumns(s web.Shape, id string) []string {
	for _, t := range s.Tables {
		if t.ID == id {
			var out []string
			for _, c := range t.Columns {
				out = append(out, c.ID+" "+c.Header)
			}
			return out
		}
	}
	return nil
}

// templateDiff compares the sheets and header rows the library writes with SIGO's template.
func templateDiff(want []sigo.Sheet, file []byte) ([]string, error) {
	sheets, err := xlsx.Read(bytes.NewReader(file), int64(len(file)))
	if err != nil {
		return nil, err
	}
	got := map[string][]string{}
	for _, s := range sheets {
		var h []string
		if len(s.Rows) > 0 {
			h = s.Rows[0]
		}
		for len(h) > 0 && strings.TrimSpace(h[len(h)-1]) == "" {
			h = h[:len(h)-1]
		}
		got[s.Name] = h
	}
	var out []string
	for _, w := range want {
		h, ok := got[w.Name]
		switch {
		case !ok:
			out = append(out, "- sheet "+w.Name)
		case !slices.Equal(h, w.Header):
			out = append(out, fmt.Sprintf("! sheet %s's header is %q, the library writes %q", w.Name, h, w.Header))
		}
	}
	return out, nil
}
