// Package apperr holds error types that the API layer maps to HTTP responses.
package apperr

import (
	"sort"
	"strings"
)

// Validation is returned for invalid user input. Fields maps input names to
// problems; Msg is an optional general message.
type Validation struct {
	Msg    string
	Fields map[string]string
}

func (e *Validation) Error() string {
	if len(e.Fields) == 0 {
		return e.Msg
	}
	keys := make([]string, 0, len(e.Fields))
	for k := range e.Fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+": "+e.Fields[k])
	}
	msg := strings.Join(parts, "; ")
	if e.Msg != "" {
		msg = e.Msg + ": " + msg
	}
	return msg
}

// Field returns a validation error for a single field.
func Field(name, problem string) *Validation {
	return &Validation{Fields: map[string]string{name: problem}}
}

// Unprocessable is returned when the input is valid but the action failed
// for a reason the user should see (for example an SSH connection error).
type Unprocessable struct{ Msg string }

func (e *Unprocessable) Error() string { return e.Msg }
