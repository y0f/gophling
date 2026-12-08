// Package widget is the reference resource; forge add resource generates new
// ones in this shape.
package widget

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Input is the transport-independent data needed to create or replace a widget.
type Input struct {
	Name        string
	Description string
	Status      string
}

// Validate enforces the limits of the WidgetInput schema in api/openapi.yaml,
// so callers that bypass the HTTP validator get the same rules.
func (in Input) Validate() error {
	switch {
	case strings.TrimSpace(in.Name) == "" || utf8.RuneCountInString(in.Name) > 200:
		return fmt.Errorf("%w: name must contain 1 to 200 characters", ErrInvalidInput)
	case utf8.RuneCountInString(in.Description) > 2000:
		return fmt.Errorf("%w: description must contain at most 2000 characters", ErrInvalidInput)
	case in.Status != "active" && in.Status != "archived":
		return fmt.Errorf("%w: status must be active or archived", ErrInvalidInput)
	}
	return nil
}

var (
	ErrNotFound     = errors.New("widget not found")
	ErrForbidden    = errors.New("forbidden")
	ErrInvalidInput = errors.New("invalid widget")
)
