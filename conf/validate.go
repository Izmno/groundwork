package conf

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// maxValidateUnwrap bounds how far a Validate error is unwrapped.
// A cycle, or a chain longer than this, is reported as one problem.
const maxValidateUnwrap = 64

// problemsForValidate turns one Validate result into load problems.
// An *Error is copied unchanged. errors.Join, and any error that unwraps to
// a list, becomes one problem per element. A single-error wrapper around
// either of those is opened so the inner pieces are not glued into one line.
func problemsForValidate(err error, g group, root reflect.Value) []Problem {
	return flattenValidate(err, g, root, 0)
}

func flattenValidate(err error, g group, root reflect.Value, depth int) []Problem {
	if err == nil {
		return nil
	}
	if depth > maxValidateUnwrap {
		return []Problem{oneValidateProblem(err, g, root)}
	}
	if ps, ok := exactConfProblems(err); ok {
		return ps
	}
	if parts, ok := unwrapJoined(err); ok {
		return flattenJoined(parts, err, g, root, depth)
	}
	if ps, ok := splitFieldJoin(err, g, root, depth); ok {
		return ps
	}
	if inner := unwrapSingle(err); inner != nil && validateSplits(inner, depth+1) {
		return flattenValidate(inner, g, root, depth+1)
	}
	return []Problem{oneValidateProblem(err, g, root)}
}

// splitFieldJoin reports each element of a join wrapped by FieldError, and
// keeps the field name on every element.
func splitFieldJoin(err error, g group, root reflect.Value, depth int) ([]Problem, bool) {
	fe, ok := err.(*fieldError) //nolint:errorlint // exact FieldError, so the field is not lost in a join
	if !ok || fe == nil {
		return nil, false
	}
	parts, jok := unwrapJoined(fe.err)
	if !jok || len(parts) == 0 {
		return nil, false
	}
	var ps []Problem
	for _, part := range parts {
		ps = append(ps, flattenValidate(FieldError(fe.field, part), g, root, depth+1)...)
	}
	return ps, true
}

func flattenJoined(parts []error, original error, g group, root reflect.Value, depth int) []Problem {
	if len(parts) == 0 {
		return []Problem{oneValidateProblem(original, g, root)}
	}
	var ps []Problem
	for _, part := range parts {
		ps = append(ps, flattenValidate(part, g, root, depth+1)...)
	}
	return ps
}

func oneValidateProblem(err error, g group, root reflect.Value) Problem {
	p := Problem{
		Op:   OpValidate,
		Env:  g.env,
		Path: g.path,
		Msg:  err.Error(),
		Err:  err,
	}
	if field, ok := fieldName(err); ok {
		switch hit := g.lookupField(field); hit.kind {
		case fieldHitOK:
			p.Env = hit.ref.env
			p.Path = hit.ref.path
			p.Secret = hit.ref.secret
			p.Msg = fieldText(err)
		case fieldHitAmbiguous:
			p.Msg = withDetail(fmt.Sprintf("field %q matches %s", field, strings.Join(hit.paths, ", ")), fieldText(err))
		case fieldHitEmpty:
			p.Msg = withDetail("empty field name", fieldText(err))
		default:
			p.Msg = withDetail(fmt.Sprintf("unknown field %q", field), fieldText(err))
		}
	}
	return maskSecretText(p, err, g, root)
}

// maskSecretText replaces secret string values that show up in the problem
// message. The wrapped error stays reachable for errors.Is and errors.As.
// Its Error text is the masked message, so printing the problem does not
// print the secret. An *Error returned from Validate is copied unchanged.
func maskSecretText(p Problem, err error, g group, root reflect.Value) Problem {
	secrets := secretValues(root, g)
	if len(secrets) == 0 || p.Msg == "" {
		return p
	}
	cleaned := p.Msg
	for _, secret := range secrets {
		cleaned = strings.ReplaceAll(cleaned, secret, SecretMask)
	}
	if cleaned == p.Msg {
		return p
	}
	p.Msg = cleaned
	p.Err = scrubbedError{msg: cleaned, err: err}
	p.Secret = true
	p.Value = ""
	return p
}

// scrubbedError is a problem's Err after a secret string was removed from
// the text. Unwrap returns the original error.
type scrubbedError struct {
	msg string
	err error
}

func (e scrubbedError) Error() string { return e.msg }

func (e scrubbedError) Unwrap() error { return e.err }

func withDetail(prefix, msg string) string {
	if msg == "" {
		return prefix
	}
	return prefix + ": " + msg
}

// fieldText is the message Load should show for a FieldError.
// A bare FieldError contributes err's text. A wrapper keeps its own text,
// which already includes that message.
func fieldText(err error) string {
	fe, ok := err.(*fieldError) //nolint:errorlint // only a bare FieldError drops nothing but the field metadata
	if !ok || fe == nil || fe.err == nil {
		return err.Error()
	}
	return fe.err.Error()
}

func fieldName(err error) (string, bool) {
	fe := outermostField(err)
	if fe == nil {
		return "", false
	}
	return fe.field, true
}

func outermostField(err error) *fieldError {
	for depth := 0; err != nil && depth < maxValidateUnwrap; depth++ {
		fe, ok := err.(*fieldError) //nolint:errorlint // the outermost FieldError names the field
		if ok {
			return fe
		}
		err = unwrapSingle(err)
	}
	return nil
}

type fieldHitKind int

const (
	fieldHitNone fieldHitKind = iota
	fieldHitOK
	fieldHitEmpty
	fieldHitAmbiguous
)

type fieldHit struct {
	kind  fieldHitKind
	ref   fieldRef
	paths []string
}

func (g group) lookupField(name string) fieldHit {
	if strings.TrimSpace(name) == "" {
		return fieldHit{kind: fieldHitEmpty}
	}
	if g.fields != nil {
		if ref, ok := g.fields[name]; ok {
			return fieldHit{kind: fieldHitOK, ref: ref}
		}
	}
	if strings.Contains(name, ".") {
		return fieldHit{kind: fieldHitNone}
	}
	var matches []fieldRef
	for _, ref := range g.fields {
		if promotedField(ref.steps) == name {
			matches = append(matches, ref)
		}
	}
	switch len(matches) {
	case 0:
		return fieldHit{kind: fieldHitNone}
	case 1:
		return fieldHit{kind: fieldHitOK, ref: matches[0]}
	default:
		paths := make([]string, len(matches))
		for i, ref := range matches {
			paths[i] = stepPath(ref.steps)
		}
		sort.Strings(paths)
		return fieldHit{kind: fieldHitAmbiguous, paths: paths}
	}
}

func promotedField(steps []nameStep) string {
	if len(steps) == 0 {
		return ""
	}
	for _, step := range steps[:len(steps)-1] {
		if !step.anon {
			return ""
		}
	}
	return steps[len(steps)-1].name
}

func stepPath(steps []nameStep) string {
	names := make([]string, len(steps))
	for i, step := range steps {
		names[i] = step.name
	}
	return strings.Join(names, ".")
}

// exactConfProblems reports problems only when err is an *Error itself.
// errors.As would also match an *Error nested in a join and drop the rest.
func exactConfProblems(err error) ([]Problem, bool) {
	ce, ok := err.(*Error) //nolint:errorlint // exact *Error, not one wrapped inside a join
	if !ok {
		return nil, false
	}
	if ce == nil {
		return []Problem{}, true
	}
	out := make([]Problem, len(ce.Problems))
	copy(out, ce.Problems)
	return out, true
}

// unwrapJoined returns the non-nil elements of an errors.Join-style error.
// ok is false when err does not unwrap to a list. An empty list is ok with
// no elements, and the caller keeps err itself so the failure is not dropped.
func unwrapJoined(err error) ([]error, bool) {
	if err == nil {
		return nil, false
	}
	if _, isConf := err.(*Error); isConf { //nolint:errorlint // *Error is handled by exactConfProblems
		return nil, false
	}
	joiner, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return nil, false
	}
	raw := joiner.Unwrap()
	parts := make([]error, 0, len(raw))
	for _, part := range raw {
		if part != nil {
			parts = append(parts, part)
		}
	}
	return parts, true
}

// unwrapSingle returns the error from Unwrap() error, or nil when err does
// not wrap exactly one error.
func unwrapSingle(err error) error {
	splitter, ok := err.(interface{ Unwrap() error })
	if !ok {
		return nil
	}
	return splitter.Unwrap()
}

// validateSplits reports whether err, or a single-error wrapper around it,
// is an *Error or a join that should be broken apart.
func validateSplits(err error, depth int) bool {
	if err == nil || depth > maxValidateUnwrap {
		return false
	}
	if _, ok := err.(*Error); ok { //nolint:errorlint // exact *Error, same as exactConfProblems
		return true
	}
	if fe, ok := err.(*fieldError); ok && fe != nil { //nolint:errorlint // a FieldError that wraps a join still splits
		parts, jok := unwrapJoined(fe.err)
		return jok && len(parts) > 0
	}
	if parts, ok := unwrapJoined(err); ok && len(parts) > 0 {
		return true
	}
	inner := unwrapSingle(err)
	if inner == nil {
		return false
	}
	return validateSplits(inner, depth+1)
}
