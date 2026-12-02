package conf

import (
	"reflect"
	"strconv"
)

// typeName is the operator-facing name of t.
// sep and kv are the separators conf uses when it parses a slice or a map.
// They are mentioned only for the outer container, which is the one the
// field tags apply to.
//
// A custom decoder or a TextUnmarshaler is "text": the whole value is one
// string, and the type owns the format. Built-in types are named for a
// person reading CONFIG.md, not with the Go type string.
func typeName(t reflect.Type, sep, kv string, decoders map[reflect.Type]decoderFunc) string {
	return formatType(t, sep, kv, decoders, true)
}

func formatType(t reflect.Type, sep, kv string, decoders map[reflect.Type]decoderFunc, layout bool) string {
	if t == nil {
		return "unknown"
	}
	orig := t
	if decoderRegistered(decoders, t) {
		return "text"
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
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
