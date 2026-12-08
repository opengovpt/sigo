package sigo_test

import (
	"bytes"
	"errors"
	"fmt"
	"time"

	"github.com/septagon-oss/sigo"
)

// Every problem is reported at once, and nothing is written.
func ExampleWriteTrainees() {
	rows := []sigo.ImportTrainee{{Name: "Ana Exemplo Teste", BirthDate: time.Date(1990, 3, 14, 0, 0, 0, 0, time.UTC),
		Sex: "F", Document: "C", DocumentNumber: "00000000 0 ZZ0", NIF: "123456780", Nationality: "PT", Origin: "PT"}}
	var file bytes.Buffer
	err := sigo.WriteTrainees(&file, rows)
	var problems sigo.Problems
	if errors.As(err, &problems) {
		for _, p := range problems {
			fmt.Println(p.Field, p.Message)
		}
	}
	fmt.Println(file.Len(), "bytes written")
	// Output:
	// Trainees[0].DocumentNumber is not a valid Cartão de Cidadão number
	// Trainees[0].NIF is not a valid NIF
	// Trainees[0].Birthplace is required for a person born in Portugal
	// 0 bytes written
}
