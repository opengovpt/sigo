package sigo

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// Problem is one thing wrong with a value, named by its field path, such as
// "Enrolments[0].Trainee.NIF".
type Problem struct {
	Field   string
	Message string
}

// Problems lists every problem found at once. Validate, EntrySheet and
// NewCertificate return it as their error.
type Problems []Problem

func (p Problems) Error() string {
	parts := make([]string, len(p))
	for i, x := range p {
		parts[i] = x.Field + ": " + x.Message
	}
	return strings.Join(parts, "; ")
}

// Validate checks the action, its entity, its modules and every enrolment,
// and returns all problems as Problems, or nil.
func (a Action) Validate() error {
	var c checker
	c.action(a)
	for i, en := range a.Enrolments {
		c.enrolment(fmt.Sprintf("Enrolments[%d]", i), a, en)
	}
	return c.err()
}

// ValidNIF reports whether s is a Portuguese tax number (NIF, or NIPC for a
// legal person): nine digits, not starting with 0, whose last digit is the
// modulo-11 check digit of the first eight (weights 9 down to 2; a result
// of 10 or 11 gives 0).
func ValidNIF(s string) bool {
	if len(s) != 9 || s[0] == '0' {
		return false
	}
	sum := 0
	for i := range 9 {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
		if i < 8 {
			sum += int(s[i]-'0') * (9 - i)
		}
	}
	check := 11 - sum%11
	if check >= 10 {
		check = 0
	}
	return int(s[8]-'0') == check
}

// ValidCC reports whether s is a Cartão de Cidadão document number: the
// 8-digit civil identification number, its check digit, two version
// characters and a final check digit, as in "00000000 0 ZZ4". Spaces and
// dashes are ignored. The whole number must pass a Luhn check in which
// letters count A=10 to Z=35.
func ValidCC(s string) bool {
	n := normalCC(s)
	if len(n) != 12 {
		return false
	}
	sum, double := 0, false
	for i := 11; i >= 0; i-- {
		ch := n[i]
		var v int
		switch {
		case ch >= '0' && ch <= '9':
			v = int(ch - '0')
		case ch >= 'A' && ch <= 'Z' && (i == 9 || i == 10):
			v = int(ch-'A') + 10
		default:
			return false
		}
		if double {
			v *= 2
			if v > 9 {
				v -= 9
			}
		}
		sum += v
		double = !double
	}
	return sum%10 == 0
}

// civilNumber is the number SIGO's trainee search calls "nº de
// identificação civil": the first eight digits of a CC document number.
func civilNumber(t Trainee) string {
	if t.IDType == CC {
		if n := normalCC(t.IDNumber); len(n) == 12 {
			return n[:8]
		}
	}
	return strings.TrimSpace(t.IDNumber)
}

func normalCC(s string) string {
	return strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(s))
}

var postalCode = regexp.MustCompile(`^[1-9][0-9]{3}-[0-9]{3}$`)

// ValidPostalCode reports whether s is a Portuguese postal code, 0000-000.
func ValidPostalCode(s string) bool { return postalCode.MatchString(s) }

// ValidFullName reports whether s looks like a full name rather than an
// abbreviated one: two or more words, none with a dot or a digit, and no
// one-letter word other than the conjunctions "e" and "y".
func ValidFullName(s string) bool {
	words := strings.Fields(s)
	if len(words) < 2 {
		return false
	}
	for _, w := range words {
		if strings.ContainsAny(w, ".0123456789") {
			return false
		}
		if utf8.RuneCountInString(w) == 1 && w != "e" && w != "y" {
			return false
		}
	}
	return true
}

type checker struct{ problems Problems }

func (c *checker) add(field, format string, args ...any) {
	c.problems = append(c.problems, Problem{field, fmt.Sprintf(format, args...)})
}

func (c *checker) err() error {
	if len(c.problems) == 0 {
		return nil
	}
	return c.problems
}

// text reports whether a required string is present, recording a problem
// when it is not.
func (c *checker) text(field, v string) bool {
	if strings.TrimSpace(v) == "" {
		c.add(field, "required")
		return false
	}
	return true
}

// date reports whether a required date is present, recording a problem
// when it is not.
func (c *checker) date(field string, t time.Time) bool {
	if t.IsZero() {
		c.add(field, "required")
		return false
	}
	return true
}

// action checks everything but the enrolments.
func (c *checker) action(a Action) {
	c.text("Entity.Name", a.Entity.Name)
	c.text("Entity.Acronym", a.Entity.Acronym)
	c.text("Entity.Place", a.Entity.Place)
	if c.text("Entity.NIPC", a.Entity.NIPC) && !ValidNIF(a.Entity.NIPC) {
		c.add("Entity.NIPC", "not a valid NIPC (check digit)")
	}
	c.text("Course", a.Course)
	if c.text("Area", a.Area) {
		if _, ok := AreaName(a.Area); !ok {
			c.add("Area", "%q is not a CNAEF education and training area", a.Area)
		}
	}
	c.text("Regime", a.Regime)
	start, end := c.date("Start", a.Start), c.date("End", a.End)
	if start && end && before(a.End, a.Start) {
		c.add("End", "before Start")
	}
	if len(a.Modules) == 0 {
		c.add("Modules", "at least one module is required")
	}
	seen := map[string]bool{}
	for i, m := range a.Modules {
		f := fmt.Sprintf("Modules[%d]", i)
		if c.text(f+".Name", m.Name) && seen[m.Name] {
			c.add(f+".Name", "%q appears twice", m.Name)
		}
		seen[m.Name] = true
		if m.Hours <= 0 {
			c.add(f+".Hours", "must be more than zero")
		}
	}
}

func (c *checker) enrolment(f string, a Action, en Enrolment) {
	t, tf := en.Trainee, f+".Trainee"
	if c.text(tf+".FullName", t.FullName) && !ValidFullName(t.FullName) {
		c.add(tf+".FullName", "must be the full name, without initials or abbreviations")
	}
	if c.date(tf+".BirthDate", t.BirthDate) && !a.Start.IsZero() && !before(t.BirthDate, a.Start) {
		c.add(tf+".BirthDate", "not before the action starts")
	}
	c.text(tf+".Birthplace", t.Birthplace)
	switch t.IDType {
	case CC:
		if c.text(tf+".IDNumber", t.IDNumber) && !ValidCC(t.IDNumber) {
			c.add(tf+".IDNumber", "not a valid Cartão de Cidadão document number (check digit)")
		}
	case BI, Passport:
		c.text(tf+".IDNumber", t.IDNumber)
	case "":
		c.add(tf+".IDType", "required")
	default:
		c.add(tf+".IDType", "%q is not CC, BI or Passport", t.IDType)
	}
	if c.date(tf+".IDValidUntil", t.IDValidUntil) && !a.End.IsZero() && before(t.IDValidUntil, a.End) {
		c.add(tf+".IDValidUntil", "the document expires before the action ends")
	}
	if t.NIF != "" && !ValidNIF(t.NIF) {
		c.add(tf+".NIF", "not a valid NIF (check digit)")
	}
	if c.text(tf+".PostalCode", t.PostalCode) && !ValidPostalCode(t.PostalCode) {
		c.add(tf+".PostalCode", "must be 0000-000")
	}
	c.text(tf+".Schooling", t.Schooling)
	c.text(f+".WorkStatus", en.WorkStatus)
	if en.Result != nil {
		names := make([]string, 0, len(en.Result.ModuleGrades))
		for name := range en.Result.ModuleGrades {
			names = append(names, name)
		}
		slices.Sort(names)
		for _, name := range names {
			if !slices.ContainsFunc(a.Modules, func(m Module) bool { return m.Name == name }) {
				c.add(f+".Result.ModuleGrades", "%q is not a module of the action", name)
			}
		}
	}
}

// before reports whether day a comes before day b, ignoring the time of day.
func before(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay*10000+int(am)*100+ad < by*10000+int(bm)*100+bd
}
