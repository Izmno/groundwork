package conf

import (
	"errors"
	"fmt"
	"strings"
)

// Op classifies one configuration problem.
type Op string

const (
	// OpTag means a struct tag is invalid or two fields share a variable name.
	OpTag Op = "tag"
	// OpParse means a value could not be decoded into the field type.
	OpParse Op = "parse"
	// OpRequired means a required variable was not present.
	OpRequired Op = "required"
	// OpNotEmpty means a notempty field resolved to an empty string, slice, or map.
	OpNotEmpty Op = "notempty"
	// OpValidate means a Validate method returned an error.
	OpValidate Op = "validate"
	// OpFile means a secret file could not be read.
	OpFile Op = "file"
	// OpUnknown means strict mode found a variable that matches no field.
	OpUnknown Op = "unknown"
)

// SecretMask is the placeholder used wherever a secret value would otherwise
// be printed.
const SecretMask = "*****"

// Problem is one reason configuration could not be loaded.
// Value is empty when the failure is not about a particular text, and is
// SecretMask when the field is secret. Err is unset for secrets so a wrapped
// parse error cannot leak the text.
type Problem struct {
	Op     Op
	Env    string
	Path   string
	Value  string
	Msg    string
	Secret bool
	Err    error
}

// Error returns a single-line description that includes the variable name and
// the Go field path when they are known.
func (p Problem) Error() string {
	loc := p.location()
	if p.Msg == "" {
		return loc
	}
	if loc == "" {
		return p.Msg
	}
	return loc + ": " + p.Msg
}

// Unwrap returns the underlying error, or nil.
func (p Problem) Unwrap() error { return p.Err }

func (p Problem) location() string {
	switch {
	case p.Env != "" && p.Path != "":
		return p.Env + " (" + p.Path + ")"
	case p.Env != "":
		return p.Env
	case p.Path != "":
		return p.Path
	default:
		return ""
	}
}

// Error is the error returned when loading finds one or more problems.
// It lists every problem so operators can fix them in one pass.
type Error struct {
	Problems []Problem
}

// Error formats the problems for an operator, one per line.
func (e *Error) Error() string {
	if e == nil || len(e.Problems) == 0 {
		return "conf: no problems"
	}
	word := "problems"
	if len(e.Problems) == 1 {
		word = "problem"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "conf: %d %s", len(e.Problems), word)
	for _, p := range e.Problems {
		b.WriteString("\n  - ")
		b.WriteString(p.Error())
	}
	return b.String()
}

// Unwrap returns each problem so errors.Is and errors.As can see them.
func (e *Error) Unwrap() []error {
	if e == nil || len(e.Problems) == 0 {
		return nil
	}
	out := make([]error, len(e.Problems))
	for i, p := range e.Problems {
		out[i] = p
	}
	return out
}

// Problems returns the problems carried by err, or nil when err is not a
// conf failure. Later errors that wrap an *Error are unwrapped.
func Problems(err error) []Problem {
	var ce *Error
	if !errors.As(err, &ce) || ce == nil {
		return nil
	}
	return ce.Problems
}

func problemsError(ps []Problem) error {
	if len(ps) == 0 {
		return nil
	}
	return &Error{Problems: ps}
}
