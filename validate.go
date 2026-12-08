package sigo

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Problem is one thing wrong with a value, named by its field path, such as "Trainees[2].NIF".
type Problem struct {
	Field   string
	Message string
}

// Problems lists every problem found at once: the import writers return it as their error.
type Problems []Problem

func (p Problems) Error() string {
	parts := make([]string, len(p))
	for i, x := range p {
		parts[i] = x.Field + ": " + x.Message
	}
	return strings.Join(parts, "; ")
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
		c.add(field, "is required")
		return false
	}
	return true
}

// date reports whether a required date is present, recording a problem
// when it is not.
func (c *checker) date(field string, t time.Time) bool {
	if t.IsZero() {
		c.add(field, "is required")
		return false
	}
	return true
}

// before reports whether day a comes before day b, ignoring the time of day.
func before(a, b time.Time) bool {
	ay, am, ad := a.Date()
	by, bm, bd := b.Date()
	return ay*10000+int(am)*100+ad < by*10000+int(bm)*100+bd
}
