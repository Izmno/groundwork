package conf

import (
	"encoding"
	"fmt"
	"net/url"
	"reflect"
	"strconv"
	"strings"
	"time"

	"log/slog"
)

var (
	durationType = reflect.TypeOf(time.Duration(0))
	timeType     = reflect.TypeOf(time.Time{})
	urlType      = reflect.TypeOf(url.URL{})
	levelType    = reflect.TypeOf(slog.Level(0))
	textType     = reflect.TypeOf((*encoding.TextUnmarshaler)(nil)).Elem()
)

type decoder struct {
	custom map[reflect.Type]decoderFunc
}

func (d decoder) decode(text string, t reflect.Type, sep, kv string) (reflect.Value, error) {
	if t == nil {
		return reflect.Value{}, fmt.Errorf("nil type")
	}
	if fn, ok := d.custom[t]; ok {
		v, err := fn(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return valueFromDecoder(t, v)
	}
	switch t {
	case durationType:
		v, err := time.ParseDuration(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(v), nil
	case timeType:
		v, err := parseTime(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(v), nil
	case urlType:
		u, err := url.Parse(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(*u), nil
	case levelType:
		lv, err := parseLevel(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(lv), nil
	}
	if v, ok, err := decodeText(text, t); ok {
		return v, err
	}
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf(text).Convert(t), nil
	case reflect.Bool:
		b, err := strconv.ParseBool(text)
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(b).Convert(t), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, err := strconv.ParseInt(text, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(n).Convert(t), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		n, err := strconv.ParseUint(text, 10, t.Bits())
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(n).Convert(t), nil
	case reflect.Float32, reflect.Float64:
		n, err := strconv.ParseFloat(text, t.Bits())
		if err != nil {
			return reflect.Value{}, err
		}
		return reflect.ValueOf(n).Convert(t), nil
	case reflect.Pointer:
		elem, err := d.decode(text, t.Elem(), sep, kv)
		if err != nil {
			return reflect.Value{}, err
		}
		p := reflect.New(t.Elem())
		p.Elem().Set(elem)
		return p, nil
	case reflect.Slice:
		return d.decodeSlice(text, t, sep, kv)
	case reflect.Map:
		return d.decodeMap(text, t, sep, kv)
	default:
		return reflect.Value{}, fmt.Errorf("unsupported type %s", t)
	}
}

func valueFromDecoder(t reflect.Type, v any) (reflect.Value, error) {
	if v == nil {
		return reflect.Value{}, fmt.Errorf("decoder for %s returned nil", t)
	}
	rv := reflect.ValueOf(v)
	if !rv.IsValid() {
		return reflect.Value{}, fmt.Errorf("decoder for %s returned nil", t)
	}
	if rv.Type() == t {
		return rv, nil
	}
	if rv.Type().AssignableTo(t) {
		out := reflect.New(t).Elem()
		out.Set(rv)
		return out, nil
	}
	if rv.Type().ConvertibleTo(t) {
		return rv.Convert(t), nil
	}
	return reflect.Value{}, fmt.Errorf("decoder returned %s, want %s", rv.Type(), t)
}

func decodeText(text string, t reflect.Type) (reflect.Value, bool, error) {
	if t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(textType) {
		v := reflect.New(t)
		u, ok := v.Interface().(encoding.TextUnmarshaler)
		if !ok {
			return reflect.Value{}, false, nil
		}
		if err := u.UnmarshalText([]byte(text)); err != nil {
			return reflect.Value{}, true, err
		}
		return v.Elem(), true, nil
	}
	if t.Implements(textType) && t.Kind() == reflect.Pointer {
		v := reflect.New(t.Elem())
		u, ok := v.Interface().(encoding.TextUnmarshaler)
		if !ok {
			return reflect.Value{}, false, nil
		}
		if err := u.UnmarshalText([]byte(text)); err != nil {
			return reflect.Value{}, true, err
		}
		return v, true, nil
	}
	return reflect.Value{}, false, nil
}

func (d decoder) decodeSlice(text string, t reflect.Type, sep, kv string) (reflect.Value, error) {
	if sep == "" {
		return reflect.Value{}, fmt.Errorf("empty separator")
	}
	out := reflect.MakeSlice(t, 0, 0)
	if strings.TrimSpace(text) == "" {
		return out, nil
	}
	parts := splitList(text, sep)
	for i, part := range parts {
		elem, err := d.decode(part, t.Elem(), sep, kv)
		if err != nil {
			return reflect.Value{}, fmt.Errorf("element %d: %w", i, err)
		}
		out = reflect.Append(out, elem)
	}
	return out, nil
}

func (d decoder) decodeMap(text string, t reflect.Type, sep, kv string) (reflect.Value, error) {
	if sep == "" || kv == "" {
		return reflect.Value{}, fmt.Errorf("empty separator")
	}
	out := reflect.MakeMap(t)
	if strings.TrimSpace(text) == "" {
		return out, nil
	}
	for _, part := range splitList(text, sep) {
		keyText, valText, ok := strings.Cut(part, kv)
		if !ok {
			return reflect.Value{}, fmt.Errorf("map entry %q must contain %q", part, kv)
		}
		key, err := d.decode(strings.TrimSpace(keyText), t.Key(), sep, kv)
		if err != nil {
			return reflect.Value{}, fmt.Errorf("map key in %q: %w", part, err)
		}
		val, err := d.decode(strings.TrimSpace(valText), t.Elem(), sep, kv)
		if err != nil {
			return reflect.Value{}, fmt.Errorf("map value in %q: %w", part, err)
		}
		out.SetMapIndex(key, val)
	}
	return out, nil
}

// splitList splits on sep, trims each piece, and drops one trailing empty
// piece so a trailing separator does not invent a value.
func splitList(text, sep string) []string {
	parts := strings.Split(text, sep)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		out = append(out, strings.TrimSpace(p))
	}
	if len(out) > 0 && out[len(out)-1] == "" {
		out = out[:len(out)-1]
	}
	return out
}

func parseTime(text string) (time.Time, error) {
	if t, err := time.Parse(time.RFC3339Nano, text); err == nil {
		return t, nil
	}
	return time.Parse(time.RFC3339, text)
}

func parseLevel(text string) (slog.Level, error) {
	var level slog.Level
	if err := level.UnmarshalText([]byte(text)); err == nil {
		return level, nil
	}
	n, err := strconv.Atoi(strings.TrimSpace(text))
	if err != nil {
		return 0, fmt.Errorf("invalid level %q (want DEBUG, INFO, WARN, ERROR, or an integer)", text)
	}
	return slog.Level(n), nil
}
