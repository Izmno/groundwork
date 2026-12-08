package conf

import "fmt"

// FieldError ties err to one field of the value whose Validate method returns
// it. field is that value's Go field name, or a dot-separated path of names
// such as "DB.URL". Load resolves it to the environment variable, including
// the active prefix and any parent structs, so the same Validate works for a
// struct loaded under different prefixes.
//
// A single name also matches a field promoted from an embedded struct when
// exactly one field matches. Use the path ("A.Name") when the short name would
// be ambiguous. A check that involves two fields can name the one an operator
// should change, or return a plain error for the whole value.
//
// FieldError returns nil when err is nil, so a helper can be passed through
// directly. Return several fields with errors.Join. Load reports one problem
// per joined error, and each FieldError points at its own variable.
//
// The text of err is what operators see. Do not put a secret value in it.
// When a secret string field's value appears in that text anyway, Load
// replaces it with [SecretMask] in the problem message. errors.Is and
// errors.As still reach err. A secret that is not a string is not replaced.
func FieldError(field string, err error) error {
	if err == nil {
		return nil
	}
	return &fieldError{field: field, err: err}
}

// FieldErrorf is FieldError with a formatted message.
// It uses [fmt.Errorf], so a %w verb wraps another error.
func FieldErrorf(field, format string, args ...any) error {
	return FieldError(field, fmt.Errorf(format, args...))
}

// fieldError is the error returned by FieldError.
// The field name is metadata for Load. The text is err unchanged, so a
// wrapper does not repeat the Go name next to the variable Load prints.
type fieldError struct {
	field string
	err   error
}

func (e *fieldError) Error() string {
	if e == nil || e.err == nil {
		return ""
	}
	return e.err.Error()
}

func (e *fieldError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.err
}
