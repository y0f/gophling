// Package widget is the reference resource; forge add resource generates new
// ones in this shape.
package widget

import (
	"errors"
	"strings"
	"unicode/utf8"
)

// Input is the transport-independent data needed to create or replace a widget.
type Input struct {
	Name        string
	Description string
	Status      string
}

func (in Input) Validate() error {
	if strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) > 200 {
		return ErrInvalidInput
	}
	return nil
}

var (
	ErrNotFound     = errors.New("widget not found")
	ErrForbidden    = errors.New("forbidden")
	ErrInvalidInput = errors.New("name must contain 1 to 200 characters")
)
