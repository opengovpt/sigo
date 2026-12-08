package fake

import (
	"slices"
	"testing"

	"github.com/septagon-oss/sigo/sigod/internal/web"
)

// Every screen sigod opens is recorded, with its search and the table the search fills.
func TestEveryScreenSigodOpensIsRecorded(t *testing.T) {
	shapes, err := Shapes()
	if err != nil {
		t.Fatal(err)
	}
	for screen, s := range web.Screens {
		sh, ok := shapes[screen]
		if !ok {
			t.Errorf("no recorded shape for %s", screen)
			continue
		}
		var controls []string
		for _, f := range sh.Forms {
			controls = append(controls, f.Controls...)
		}
		if !slices.Contains(controls, "link "+s.Search) {
			t.Errorf("%s: the recorded screen has no %s", screen, s.Search)
		}
		if !slices.ContainsFunc(sh.Tables, func(t web.TableShape) bool { return t.ID == web.Results }) {
			t.Errorf("%s: the recorded screen has no table %s", screen, web.Results)
		}
	}
}
