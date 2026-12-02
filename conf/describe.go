package conf

import (
	"fmt"
	"net/url"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/Izmno/groundwork/internal/walk"
)

// Field is one value discovered from a struct. It is a leaf: nested structs
// are expanded rather than listed on their own.
type Field struct {
	// Env is the environment variable name.
	Env string
	// Path is the Go field path from the root, such as "DB.URL".
	// Names of flattened anonymous structs are omitted. A named struct marked
	// inline keeps its Go path and drops only the environment segment.
	Path string
	// Type is the name an operator should read, such as "duration (e.g. 300ms)",
	// "url", or "list of string separated by \",\"". It is not the Go type.
	Type string
	// Default is the raw default tag. It is meaningful when HasDefault is set,
	// including when the tag itself is empty.
	Default string
	// HasDefault reports whether a default tag is present.
	HasDefault bool
	// Required reports whether the variable must be present.
	Required bool
	// NotEmpty reports whether an empty string, slice, or map is a load error.
	NotEmpty bool
	// Secret reports whether the value is masked and may be read from File.
	Secret bool
	// File is the environment variable that names a file for a secret.
	// It is Env with "_FILE" appended, and it is empty when Secret is false.
	// When Env and File are both set, Env wins, even if Env is empty.
	// Trailing newlines are removed from the file.
	File string
	// Description is the desc tag.
	Description string
}

// Source says where Explain believes a value came from.
// Explain infers this by comparing the current value with the environment and
// the default tag. A pre-filled value that happens to equal the default is
// reported as default.
type Source string

const (
	// SourceEnv means the variable itself is set.
	SourceEnv Source = "env"
	// SourceFile means a secret was taken from the NAME_FILE variable.
	SourceFile Source = "file"
	// SourceDefault means the value matches the default tag and no variable is set.
	SourceDefault Source = "default"
	// SourceCode means the value is non-zero, matches no default, and no variable is set.
	SourceCode Source = "code"
	// SourceUnset means the value is zero and neither a variable nor a matching default applies.
	SourceUnset Source = "unset"
)

// Binding is one field together with its current value and inferred source.
// Secret values are already masked.
type Binding struct {
	Env    string
	Path   string
	Type   string
	Value  string
	Source Source
	Secret bool
}

// Describe lists the leaf fields of T. T must be a struct.
// Pass Prefix and WithDecoder when they change names, which types are leaves,
// or the name shown in Field.Type. Field.Type is written for an operator.
func Describe[T any](opts ...Option) ([]Field, error) {
	typ := reflect.TypeOf((*T)(nil)).Elem()
	if typ.Kind() != reflect.Struct {
		return nil, fmt.Errorf("conf: Describe requires a struct type, got %s", typ)
	}
	s, sch, err := schemaFor(typ, opts)
	if err != nil {
		return nil, err
	}
	_ = s
	return fieldsOf(sch), nil
}

// Inspect explains each leaf of v, which may be a struct or a pointer to one.
// opts should match the options used to load v.
func Inspect(v any, opts ...Option) ([]Binding, error) {
	root, err := structValue(v)
	if err != nil {
		return nil, err
	}
	s, sch, err := schemaFor(root.Type(), opts)
	if err != nil {
		return nil, err
	}
	dec := decoder{custom: s.decoders}
	out := make([]Binding, 0, len(sch.leaves))
	for _, f := range sch.leaves {
		if f.broken {
			continue
		}
		cur, ok := walk.Lookup(root, f.index)
		binding := Binding{
			Env:    f.env,
			Path:   f.path,
			Type:   f.display,
			Source: sourceOf(s, dec, f, cur, ok),
			Secret: f.secret,
		}
		if f.secret {
			binding.Value = SecretMask
		} else if !ok {
			binding.Value = "<nil>"
		} else {
			binding.Value = formatValue(cur)
		}
		out = append(out, binding)
	}
	return out, nil
}

// Explain renders Inspect as one line per field:
//
//	[env] ORDERS_PORT (HTTP.Port) = 8080
//	[file] ORDERS_TOKEN (Token) = *****
func Explain(v any, opts ...Option) (string, error) {
	bindings, err := Inspect(v, opts...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, item := range bindings {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "[%s] %s (%s) = %s", item.Source, item.Env, item.Path, item.Value)
	}
	return b.String(), nil
}

// Markdown renders Describe as a table suitable for a README.
// The Not empty column is yes when the notempty flag is set.
// A secret's variable cell names Env and File. When the table has a secret,
// a note under it explains that File is a path and that Env wins.
func Markdown[T any](opts ...Option) (string, error) {
	fields, err := Describe[T](opts...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("| Variable | Type | Required | Not empty | Secret | Default | Description |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- | --- |\n")
	for _, f := range fields {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s | %s |\n",
			markdownVariable(f),
			markdownCode(f.Type),
			yesNo(f.Required),
			yesNo(f.NotEmpty),
			yesNo(f.Secret),
			markdownDefault(f),
			escapeCell(f.Description),
		)
	}
	writeSecretFileNote(&b, fields)
	return b.String(), nil
}

// DotEnv renders Describe as the body of a .env.example file.
//
// Each field is a comment block followed by one assignment. The block is the
// desc tag, one line at a time, then a "# type: T" line. The words "required",
// "notempty", and "secret" are added to that line when those flags are set.
//
// A default that is not secret is written as NAME=value and left active, so a
// dotenv loader sets it. An explicit empty default is still written as NAME=.
// Required variables with no such value are written as NAME= and left active,
// which shows what still has to be filled in. Optional variables with nothing
// to write are written as "# NAME=". Loaders skip a full-line comment, so the
// variable stays unset and conf keeps the zero value. Secret defaults are
// omitted. An optional secret is commented out as well, so the sample does
// not contain the secret and the default still applies while the variable is
// unset. An active empty assignment would count as set and fail to parse for
// types such as time.Duration and slog.Level.
//
// A secret also gets a commented NAME_FILE= line. The line says that the file
// is a path, that trailing newlines are removed, and that NAME wins when both
// are set, even if NAME is empty. The assignment stays a comment because an
// empty path is a file error.
func DotEnv[T any](opts ...Option) (string, error) {
	fields, err := Describe[T](opts...)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for i, f := range fields {
		if i > 0 {
			b.WriteByte('\n')
		}
		writeDotEnvField(&b, f)
	}
	return b.String(), nil
}

func writeDotEnvField(b *strings.Builder, f Field) {
	if f.Description != "" {
		for _, line := range strings.Split(f.Description, "\n") {
			fmt.Fprintf(b, "# %s\n", line)
		}
	}
	fmt.Fprintf(b, "# type: %s", f.Type)
	if f.Required {
		b.WriteString(" required")
	}
	if f.NotEmpty {
		b.WriteString(" notempty")
	}
	if f.Secret {
		b.WriteString(" secret")
	}
	b.WriteByte('\n')
	writeDotEnvFile(b, f)
	// Publish a default only when it is not a secret. Anything else with an
	// empty assignment is commented out unless the variable is required.
	// The file alternative stays a comment: an empty path is a file error.
	showDefault := f.HasDefault && !f.Secret
	val := ""
	if showDefault {
		val = f.Default
	}
	if !showDefault && !f.Required {
		fmt.Fprintf(b, "# %s=\n", f.Env)
	} else {
		fmt.Fprintf(b, "%s=%s\n", f.Env, val)
	}
	if f.File != "" {
		fmt.Fprintf(b, "# %s=\n", f.File)
	}
}

func writeDotEnvFile(b *strings.Builder, f Field) {
	if f.File == "" {
		return
	}
	fmt.Fprintf(b, "# %s is a path to a file. ", f.File)
	b.WriteString("Trailing newlines are removed. ")
	fmt.Fprintf(b, "%s wins when both are set, even if %s is empty.\n", f.Env, f.Env)
}

func secretFile(f *leaf) string {
	if f == nil || !f.secret {
		return ""
	}
	return fileVar(f.env)
}

func markdownVariable(f Field) string {
	name := markdownCode(f.Env)
	if f.File != "" {
		name += " or " + markdownCode(f.File)
	}
	return name
}

func markdownCode(s string) string {
	s = strings.ReplaceAll(s, "`", "'")
	s = strings.ReplaceAll(s, "|", "\\|")
	return "`" + s + "`"
}

func writeSecretFileNote(b *strings.Builder, fields []Field) {
	for _, f := range fields {
		if f.File == "" {
			continue
		}
		b.WriteString("\nA secret may be set with the variable or with the variable plus `")
		b.WriteString(fileVarSuffix)
		b.WriteString("`, a path to a file. Trailing newlines are removed. ")
		b.WriteString("When both are set, the variable wins, even if it is empty.\n")
		return
	}
}

func schemaFor(t reflect.Type, opts []Option) (*settings, *schema, error) {
	s, err := newSettings(opts)
	if err != nil {
		return nil, nil, &Error{Problems: []Problem{{Op: OpTag, Msg: err.Error(), Err: err}}}
	}
	b := newBuilder(s)
	b.build(t)
	if err := problemsError(b.problems); err != nil {
		return nil, nil, err
	}
	return s, &b.schema, nil
}

func fieldsOf(sch *schema) []Field {
	out := make([]Field, 0, len(sch.leaves))
	for _, f := range sch.leaves {
		if f.broken {
			continue
		}
		out = append(out, Field{
			Env:         f.env,
			Path:        f.path,
			Type:        f.display,
			Default:     f.def,
			HasDefault:  f.hasDef,
			Required:    f.required,
			NotEmpty:    f.notEmpty,
			Secret:      f.secret,
			File:        secretFile(f),
			Description: f.desc,
		})
	}
	return out
}

func sourceOf(s *settings, dec decoder, f *leaf, cur reflect.Value, ok bool) Source {
	if _, found := s.lookup(f.env); found {
		return SourceEnv
	}
	if f.secret {
		if _, found := s.lookup(fileVar(f.env)); found {
			return SourceFile
		}
	}
	if f.hasDef && ok && matchesDefault(dec, f, cur) {
		return SourceDefault
	}
	if !ok || cur.IsZero() {
		return SourceUnset
	}
	return SourceCode
}

func matchesDefault(dec decoder, f *leaf, cur reflect.Value) bool {
	want, err := dec.decode(f.def, f.typ, f.sep, f.kv)
	if err != nil || !cur.IsValid() || !cur.CanInterface() || !want.IsValid() {
		return false
	}
	return reflect.DeepEqual(cur.Interface(), want.Interface())
}

func formatValue(v reflect.Value) string {
	if !v.IsValid() {
		return "<nil>"
	}
	for v.Kind() == reflect.Pointer {
		if v.IsNil() {
			return "<nil>"
		}
		if !v.Elem().CanInterface() && v.Elem().Kind() == reflect.Struct {
			return "<unavailable>"
		}
		v = v.Elem()
	}
	if !v.CanInterface() {
		return "<unavailable>"
	}
	switch v.Kind() {
	case reflect.String:
		return strconv.Quote(v.String())
	case reflect.Slice, reflect.Array:
		if v.Kind() == reflect.Slice && v.IsNil() {
			return "<nil>"
		}
		parts := make([]string, v.Len())
		for i := 0; i < v.Len(); i++ {
			parts[i] = formatValue(v.Index(i))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case reflect.Map:
		if v.IsNil() {
			return "<nil>"
		}
		keys := v.MapKeys()
		sort.Slice(keys, func(i, j int) bool {
			return fmt.Sprint(keys[i].Interface()) < fmt.Sprint(keys[j].Interface())
		})
		parts := make([]string, len(keys))
		for i, key := range keys {
			parts[i] = formatValue(key) + ":" + formatValue(v.MapIndex(key))
		}
		return "{" + strings.Join(parts, ", ") + "}"
	}
	switch v.Type() {
	case timeType:
		t := v.Interface().(time.Time)
		if t.IsZero() {
			return "0001-01-01T00:00:00Z"
		}
		return t.Format(time.RFC3339Nano)
	case urlType:
		u := v.Interface().(url.URL)
		return strconv.Quote(u.String())
	default:
		return fmt.Sprint(v.Interface())
	}
}

func structValue(v any) (reflect.Value, error) {
	if v == nil {
		return reflect.Value{}, fmt.Errorf("conf: nil value")
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() == reflect.Pointer {
		if rv.IsNil() {
			return reflect.Value{}, fmt.Errorf("conf: nil pointer")
		}
		rv = rv.Elem()
	}
	if rv.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("conf: expected a struct, got %s", rv.Kind())
	}
	return rv, nil
}

func yesNo(v bool) string {
	if v {
		return "yes"
	}
	return ""
}

func markdownDefault(f Field) string {
	if !f.HasDefault {
		return ""
	}
	if f.Secret {
		return "`" + SecretMask + "`"
	}
	return "`" + strings.ReplaceAll(f.Default, "`", "'") + "`"
}

func escapeCell(s string) string {
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "|", "\\|")
	return s
}
