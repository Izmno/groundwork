package conf

import (
	"bytes"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"

	"github.com/Izmno/groundwork/internal/walk"
)

// Load decodes T from the environment, or from the source selected by opts.
// T must be a struct, not a pointer. On error the returned value may be
// partially filled; always check the error before using it.
//
// A set variable wins, then default, then the zero value. required fails when
// its variable is unset. notempty fails when the loaded value is empty.
// secret masks the value in errors and also reads NAME_FILE. Every problem
// is returned together.
func Load[T any](opts ...Option) (T, error) {
	var zero T
	typ := reflect.TypeOf((*T)(nil)).Elem()
	if typ.Kind() != reflect.Struct {
		return zero, fmt.Errorf("conf: Load requires a struct type, got %s", typ)
	}
	var dst T
	err := LoadInto(&dst, opts...)
	return dst, err
}

// MustLoad is Load, panicking with the error when loading fails.
// It is meant for short programs where a bad configuration should abort.
func MustLoad[T any](opts ...Option) T {
	v, err := Load[T](opts...)
	if err != nil {
		panic(err)
	}
	return v
}

// LoadInto decodes configuration into dst, which must be a non-nil pointer to
// a struct. Fields that are already non-zero are preserved when the variable
// is unset and a default would otherwise apply. A set variable always wins.
func LoadInto(dst any, opts ...Option) error {
	root, err := structPtr(dst)
	if err != nil {
		return err
	}
	s, err := newSettings(opts)
	if err != nil {
		return &Error{Problems: []Problem{{Op: OpTag, Msg: err.Error(), Err: err}}}
	}
	b := newBuilder(s)
	b.build(root.Type())
	ps := append([]Problem{}, b.problems...)
	ps = append(ps, apply(root, &b.schema, s, true)...)
	return problemsError(ps)
}

// ApplyDefaults writes default tags into dst without reading the environment.
// Only fields that are still zero change, so constructors can pre-fill a value
// and let the tag supply the rest. dst must be a non-nil pointer to a struct.
// Required and notempty checks, and Validate, run during Load, not here.
func ApplyDefaults(dst any) error {
	root, err := structPtr(dst)
	if err != nil {
		return err
	}
	s, err := newSettings(nil)
	if err != nil {
		return err
	}
	b := newBuilder(s)
	b.build(root.Type())
	ps := append([]Problem{}, b.problems...)
	ps = append(ps, apply(root, &b.schema, s, false)...)
	return problemsError(ps)
}

func structPtr(dst any) (reflect.Value, error) {
	if dst == nil {
		return reflect.Value{}, fmt.Errorf("conf: nil destination")
	}
	rv := reflect.ValueOf(dst)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return reflect.Value{}, fmt.Errorf("conf: destination must be a non-nil pointer to a struct")
	}
	elem := rv.Elem()
	if elem.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("conf: destination must be a pointer to a struct, got %s", elem.Kind())
	}
	return elem, nil
}

// apply fills root. When useEnv is false, only defaults are applied.
func apply(root reflect.Value, sch *schema, s *settings, useEnv bool) []Problem {
	dec := decoder{custom: s.decoders}
	var ps []Problem
	// A parse or file error means the configured text never became the field
	// value. notempty skips those leaves so the earlier problem stands alone.
	blocked := map[*leaf]struct{}{}
	for _, f := range sch.leaves {
		if f.broken || !f.hasDef {
			continue
		}
		cur, ok := walk.Lookup(root, f.index)
		if ok && !cur.IsZero() {
			continue
		}
		val, err := dec.decode(f.def, f.typ, f.sep, f.kv)
		if err != nil {
			blocked[f] = struct{}{}
			ps = append(ps, parseProblem(f, f.def, err))
			continue
		}
		if err := walk.Set(root, f.index, val); err != nil {
			blocked[f] = struct{}{}
			ps = append(ps, Problem{Op: OpParse, Env: f.env, Path: f.path, Msg: err.Error(), Err: err})
		}
	}
	if !useEnv {
		return ps
	}
	for _, f := range sch.leaves {
		if f.broken {
			continue
		}
		raw, ok, err := lookupLeaf(s, f)
		if err != nil {
			blocked[f] = struct{}{}
			ps = append(ps, fileProblem(f, err))
			continue
		}
		if !ok {
			continue
		}
		val, err := dec.decode(raw, f.typ, f.sep, f.kv)
		if err != nil {
			blocked[f] = struct{}{}
			ps = append(ps, parseProblem(f, raw, err))
			continue
		}
		if err := walk.Set(root, f.index, val); err != nil {
			blocked[f] = struct{}{}
			ps = append(ps, Problem{Op: OpParse, Env: f.env, Path: f.path, Msg: err.Error(), Err: err})
		}
	}
	for _, f := range sch.leaves {
		if f.broken || !f.required {
			continue
		}
		// A required field allocates nil struct pointers along its path,
		// including when the variable is missing and nothing else was applied.
		// The leaf itself stays unchanged.
		if err := walk.Ensure(root, f.index); err != nil {
			ps = append(ps, Problem{Op: OpParse, Env: f.env, Path: f.path, Msg: err.Error(), Err: err})
		}
		if !leafPresent(s, f) {
			ps = append(ps, Problem{
				Op:   OpRequired,
				Env:  f.env,
				Path: f.path,
				Msg:  "required variable is not set",
			})
		}
	}
	ps = append(ps, notEmptyProblems(root, sch, blocked)...)
	ps = append(ps, validateGroups(root, sch.groups)...)
	ps = append(ps, strictProblems(s, sch)...)
	return ps
}

// secretValues lists the secret strings on g, longest first, so a shorter
// secret that is a prefix of a longer one is not substituted first.
// Only string values are listed. A secret made only of '*' is skipped so
// the mask cannot grow by replacing itself.
func secretValues(root reflect.Value, g group) []string {
	if len(g.fields) == 0 {
		return nil
	}
	seen := map[string]struct{}{}
	var out []string
	for _, ref := range g.fields {
		if !ref.secret {
			continue
		}
		text := secretString(root, ref.index)
		if !maskableSecret(text) {
			continue
		}
		if _, ok := seen[text]; ok {
			continue
		}
		seen[text] = struct{}{}
		out = append(out, text)
	}
	sort.Slice(out, func(i, j int) bool {
		if len(out[i]) != len(out[j]) {
			return len(out[i]) > len(out[j])
		}
		return out[i] < out[j]
	})
	return out
}

func maskableSecret(secret string) bool {
	if secret == "" || secret == SecretMask {
		return false
	}
	for _, r := range secret {
		if r != '*' {
			return true
		}
	}
	return false
}

func secretString(root reflect.Value, index []int) string {
	v, ok := walk.Lookup(root, index)
	if !ok || !v.IsValid() {
		return ""
	}
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return ""
		}
		v = v.Elem()
	}
	if v.Kind() != reflect.String {
		return ""
	}
	return v.String()
}

func validateGroups(root reflect.Value, groups []group) []Problem {
	var ps []Problem
	for _, g := range groups {
		err := callValidate(groupValue(root, g))
		ps = append(ps, problemsForValidate(err, g, root)...)
	}
	return ps
}

func groupValue(root reflect.Value, g group) reflect.Value {
	if g.root {
		return root
	}
	v, ok := walk.Lookup(root, g.index)
	if !ok {
		return reflect.Value{}
	}
	return v
}

func callValidate(v reflect.Value) error {
	if !v.IsValid() {
		return nil
	}
	if v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return nil
		}
		if ok, err := invokeValidator(v); ok {
			return err
		}
		v = v.Elem()
	}
	if ok, err := invokeValidator(v); ok {
		return err
	}
	if v.CanAddr() {
		if ok, err := invokeValidator(v.Addr()); ok {
			return err
		}
	}
	return nil
}

func invokeValidator(v reflect.Value) (bool, error) {
	if !v.IsValid() || !v.CanInterface() {
		return false, nil
	}
	val, ok := v.Interface().(Validator)
	if !ok {
		return false, nil
	}
	return true, val.Validate()
}

// notEmptyProblems reports fields whose resolved value is empty.
// An unset field is empty unless a default or a value set in code filled it.
// Nil slices and maps are empty, as are length zero. Pointers are followed.
func notEmptyProblems(root reflect.Value, sch *schema, blocked map[*leaf]struct{}) []Problem {
	var ps []Problem
	for _, f := range sch.leaves {
		if f.broken || !f.notEmpty {
			continue
		}
		if _, skip := blocked[f]; skip {
			continue
		}
		cur, ok := walk.Lookup(root, f.index)
		if ok && !valueEmpty(cur) {
			continue
		}
		ps = append(ps, emptyProblem(f))
	}
	return ps
}

func valueEmpty(v reflect.Value) bool {
	if !v.IsValid() {
		return true
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return true
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String, reflect.Slice, reflect.Map:
		return v.Len() == 0
	default:
		return false
	}
}

func emptyProblem(f *leaf) Problem {
	p := Problem{
		Op:   OpNotEmpty,
		Env:  f.env,
		Path: f.path,
		Msg:  "value is empty",
	}
	if f.secret {
		// Emptiness is the failure, so there is no text to mask. Secret still
		// marks the problem so a caller does not print a value.
		p.Secret = true
	}
	return p
}

// fileVarSuffix is appended to a secret's variable to name the file that
// holds the value. Load, strict mode, and generated docs share this suffix.
const fileVarSuffix = "_FILE"

// fileVar is the environment variable that names a file for the secret env.
func fileVar(env string) string {
	return env + fileVarSuffix
}

func lookupLeaf(s *settings, f *leaf) (raw string, ok bool, err error) {
	if v, found := s.lookup(f.env); found {
		return v, true, nil
	}
	if !f.secret {
		return "", false, nil
	}
	path, found := s.lookup(fileVar(f.env))
	if !found {
		return "", false, nil
	}
	path = strings.TrimSpace(path)
	if path == "" {
		return "", true, fmt.Errorf("%s is empty", fileVar(f.env))
	}
	text, readErr := readSecretFile(path)
	if readErr != nil {
		return "", true, fmt.Errorf("cannot read %q: %w", path, readErr)
	}
	return text, true, nil
}

func leafPresent(s *settings, f *leaf) bool {
	if _, ok := s.lookup(f.env); ok {
		return true
	}
	if f.secret {
		if _, ok := s.lookup(fileVar(f.env)); ok {
			return true
		}
	}
	return false
}

func readSecretFile(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(bytes.TrimRight(b, "\r\n")), nil
}

func parseProblem(f *leaf, raw string, err error) Problem {
	if f.secret {
		return Problem{
			Op:     OpParse,
			Env:    f.env,
			Path:   f.path,
			Value:  SecretMask,
			Secret: true,
			Msg:    fmt.Sprintf("cannot parse value as %s", f.typ),
		}
	}
	return Problem{
		Op:    OpParse,
		Env:   f.env,
		Path:  f.path,
		Value: raw,
		Msg:   fmt.Sprintf("cannot parse %q as %s: %s", raw, f.typ, err.Error()),
		Err:   err,
	}
}

func fileProblem(f *leaf, err error) Problem {
	return Problem{
		Op:     OpFile,
		Env:    fileVar(f.env),
		Path:   f.path,
		Secret: true,
		Msg:    err.Error(),
		Err:    err,
	}
}
