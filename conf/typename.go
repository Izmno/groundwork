package conf

import (
	"reflect"
	"strconv"
	"strings"

	"github.com/Izmno/groundwork/internal/walk"
)

// TypeNamer is implemented by a field type that wants a readable name in
// Describe, Markdown, and DotEnv. ConfType returns a short hint an operator
// can follow, such as "HH:MM" or "json|text".
//
// The method may have a value or pointer receiver. ConfType is called on the
// zero value, so it must not depend on a decoded value. An empty or
// all-whitespace result is ignored and conf uses its built-in name. Pointers
// are not part of the name: *T uses T's hint. A hint on a list or a map
// replaces the whole name, including the separator note.
type TypeNamer interface {
	ConfType() string
}

var typeNamerType = reflect.TypeOf((*TypeNamer)(nil)).Elem()

// typeName is the operator-facing name of t.
// sep and kv are the separators conf uses when it parses a slice or a map.
// They are mentioned only for the outer container, which is the one the
// field tags apply to.
//
// TypeNamer wins when ConfType returns text. Otherwise a custom decoder or a
// TextUnmarshaler is "text": the whole value is one string, and the type owns
// the format. Built-in types are named for a person reading CONFIG.md, not
// with the Go type string.
func typeName(t reflect.Type, sep, kv string, decoders map[reflect.Type]decoderFunc) string {
	return formatType(t, sep, kv, decoders, true)
}

func formatType(t reflect.Type, sep, kv string, decoders map[reflect.Type]decoderFunc, layout bool) string {
	if t == nil {
		return "unknown"
	}
	if name, ok := confTypeOf(t); ok {
		return name
	}
	orig := t
	if decoderRegistered(decoders, t) {
		return "text"
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
		if name, ok := confTypeOf(t); ok {
			return name
		}
		if decoderRegistered(decoders, t) {
			return "text"
		}
	}
	if name, ok := scalarName(t); ok {
		return name
	}
	switch t.Kind() {
	case reflect.Slice:
		return listName(t, sep, decoders, layout)
	case reflect.Map:
		return mapName(t, sep, kv, decoders, layout)
	case reflect.String, reflect.Bool,
		reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr,
		reflect.Float32, reflect.Float64:
		return t.Kind().String()
	default:
		if isText(orig) || isText(t) {
			return "text"
		}
		return t.String()
	}
}

// confTypeOf returns the hint from ConfType when t implements TypeNamer.
// A pointer receiver is called on a non-nil pointer to the zero value.
func confTypeOf(t reflect.Type) (string, bool) {
	if t == nil || t.Kind() == reflect.Interface || !walk.Implements(t, typeNamerType) {
		return "", false
	}
	v := confTypeValue(t)
	if !v.IsValid() {
		return "", false
	}
	m := v.MethodByName("ConfType")
	if !m.IsValid() {
		return "", false
	}
	out := m.Call(nil)
	if len(out) != 1 || out[0].Kind() != reflect.String {
		return "", false
	}
	s := strings.Join(strings.Fields(out[0].String()), " ")
	if s == "" {
		return "", false
	}
	return s, true
}

func confTypeValue(t reflect.Type) reflect.Value {
	if t.Kind() == reflect.Pointer {
		p := reflect.New(t.Elem())
		fillNilPointers(p.Elem())
		return p
	}
	if t.Implements(typeNamerType) {
		return reflect.Zero(t)
	}
	p := reflect.New(t)
	fillNilPointers(p.Elem())
	return p
}

// fillNilPointers allocates nil pointers so a pointer receiver is not nil.
func fillNilPointers(v reflect.Value) {
	for v.IsValid() && v.Kind() == reflect.Pointer {
		if v.IsNil() {
			if !v.CanSet() {
				return
			}
			v.Set(reflect.New(v.Type().Elem()))
		}
		v = v.Elem()
	}
}

func decoderRegistered(decoders map[reflect.Type]decoderFunc, t reflect.Type) bool {
	if len(decoders) == 0 || t == nil {
		return false
	}
	_, ok := decoders[t]
	return ok
}

func scalarName(t reflect.Type) (string, bool) {
	switch t {
	case durationType:
		return "duration (e.g. 300ms)", true
	case timeType:
		return "time (RFC3339)", true
	case urlType:
		return "url", true
	case levelType:
		return "log level (DEBUG, INFO, WARN, ERROR, or an integer)", true
	default:
		return "", false
	}
}

func listName(t reflect.Type, sep string, decoders map[reflect.Type]decoderFunc, layout bool) string {
	name := "list of " + formatType(t.Elem(), sep, "", decoders, false)
	if !layout {
		return name
	}
	return name + " separated by " + strconv.Quote(sepOrComma(sep))
}

func mapName(t reflect.Type, sep, kv string, decoders map[reflect.Type]decoderFunc, layout bool) string {
	key := formatType(t.Key(), "", "", decoders, false)
	elem := formatType(t.Elem(), "", "", decoders, false)
	name := "map of " + key + " to " + elem
	if !layout {
		return name
	}
	return name + " separated by " + strconv.Quote(sepOrComma(sep)) + " and " + strconv.Quote(kvOrColon(kv))
}

func sepOrComma(sep string) string {
	if sep == "" {
		return ","
	}
	return sep
}

func kvOrColon(kv string) string {
	if kv == "" {
		return ":"
	}
	return kv
}
