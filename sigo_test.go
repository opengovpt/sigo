package sigo

import (
	"testing"
	"time"
)

func day(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

func TestValidNIF(t *testing.T) {
	for _, tc := range []struct {
		nif  string
		want bool
	}{
		{"500697256", true},  // EDP - Energias de Portugal, public NIPC
		{"504499777", true},  // Galp Energia SGPS, public NIPC
		{"123456789", true},  // worked example: 12345678 sums to 156, 156 mod 11 = 2, check 9
		{"100000010", true},  // remainder 0 gives check digit 0
		{"100000070", true},  // remainder 1 gives check digit 0
		{"500697257", false}, // wrong check digit
		{"100000071", false}, // remainder 1 must not give 10 or 1
		{"000000000", false}, // passes the sum but no NIF starts with 0
		{"12345678", false},
		{"1234567890", false},
		{"12345678a", false},
		{"", false},
	} {
		if got := ValidNIF(tc.nif); got != tc.want {
			t.Errorf("ValidNIF(%q) = %v, want %v", tc.nif, got, tc.want)
		}
	}
}

func TestValidCC(t *testing.T) {
	for _, tc := range []struct {
		number string
		want   bool
	}{
		{"00000000 0 ZZ4", true}, // python-stdnum's documented example
		{"000000000ZZ4", true},
		{"00000000-0 zz4", true}, // dashes, spaces and case are ignored
		{"12345678 9 ZY3", true},
		{"98765432 1 ZX5", true},
		{"00000000 0 ZZ3", false}, // wrong last check digit
		{"12345678 9 ZY4", false},
		{"00000000 A ZZ4", false}, // letter where the civil number's check digit goes
		{"00000000 0 ZZA", false}, // letter as the last check digit
		{"00000000 0 ZZ", false},
		{"", false},
	} {
		if got := ValidCC(tc.number); got != tc.want {
			t.Errorf("ValidCC(%q) = %v, want %v", tc.number, got, tc.want)
		}
	}
}

func TestValidPostalCode(t *testing.T) {
	for _, tc := range []struct {
		code string
		want bool
	}{
		{"4700-123", true},
		{"1000-001", true},
		{"1000001", false},
		{"1000 001", false},
		{"1000-01", false},
		{"0000-000", false},
	} {
		if got := ValidPostalCode(tc.code); got != tc.want {
			t.Errorf("ValidPostalCode(%q) = %v, want %v", tc.code, got, tc.want)
		}
	}
}

func TestValidFullName(t *testing.T) {
	for _, tc := range []struct {
		name string
		want bool
	}{
		{"Ana Exemplo Teste", true},
		{"Rui Exemplo dos Testes", true},
		{"Joana d'Almeida e Castro", true},
		{"Ana M. Pereira", false},
		{"Ana M Pereira", false},
		{"Pereira", false},
		{"Ana Pereira 2", false},
		{"   ", false},
	} {
		if got := ValidFullName(tc.name); got != tc.want {
			t.Errorf("ValidFullName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestAreas(t *testing.T) {
	if a, ok := Find(Areas, "481"); !ok || a.Name != "Ciências informáticas" {
		t.Errorf("481 is %+v, %v", a, ok)
	}
	if _, ok := Find(Areas, "482 "); ok {
		t.Error(`"482 " was found`)
	}
	for i := 1; i < len(Areas); i++ {
		if Areas[i-1].Code >= Areas[i].Code {
			t.Errorf("%s comes before %s", Areas[i-1].Code, Areas[i].Code)
		}
	}
}
