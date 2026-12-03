package conf

// maxValidateUnwrap bounds how far a Validate error is unwrapped.
// A cycle, or a chain longer than this, is reported as one problem.
const maxValidateUnwrap = 64

// problemsForValidate turns one Validate result into load problems.
// An *Error is copied unchanged. errors.Join, and any error that unwraps to
// a list, becomes one problem per element. A single-error wrapper around
// either of those is opened so the inner pieces are not glued into one line.
func problemsForValidate(err error, g group) []Problem {
	return flattenValidate(err, g, 0)
}

func flattenValidate(err error, g group, depth int) []Problem {
	if err == nil {
		return nil
	}
	if depth > maxValidateUnwrap {
		return []Problem{oneValidateProblem(err, g)}
	}
	if ps, ok := exactConfProblems(err); ok {
		return ps
	}
	if parts, ok := unwrapJoined(err); ok {
		return flattenJoined(parts, err, g, depth)
	}
	if inner := unwrapSingle(err); inner != nil && validateSplits(inner, depth+1) {
		return flattenValidate(inner, g, depth+1)
	}
	return []Problem{oneValidateProblem(err, g)}
}

func flattenJoined(parts []error, original error, g group, depth int) []Problem {
	if len(parts) == 0 {
		return []Problem{oneValidateProblem(original, g)}
	}
	var ps []Problem
	for _, part := range parts {
		ps = append(ps, flattenValidate(part, g, depth+1)...)
	}
	return ps
}

func oneValidateProblem(err error, g group) Problem {
	return Problem{
		Op:   OpValidate,
		Env:  g.env,
		Path: g.path,
		Msg:  err.Error(),
		Err:  err,
	}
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
	if parts, ok := unwrapJoined(err); ok && len(parts) > 0 {
		return true
	}
	inner := unwrapSingle(err)
	if inner == nil {
		return false
	}
	return validateSplits(inner, depth+1)
}
