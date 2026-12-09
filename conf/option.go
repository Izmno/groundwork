package conf

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
)

// LookupFunc returns the value of a variable.
// ok is false when the variable is unset. An empty value with ok true means
// the variable was set to the empty string, which counts as present.
type LookupFunc func(key string) (value string, ok bool)

// Option changes how Load, Describe, and Explain read configuration.
// Later options win when they set the same knob. Options do not share mutable
// state across calls, so Load is safe to run in parallel.
type Option func(*settings)

type decoderFunc func(string) (any, error)

type settings struct {
	prefix      string
	lookup      LookupFunc
	keys        func() []string
	fromProcess bool
	strict      bool
	decoders    map[reflect.Type]decoderFunc
}

func newSettings(opts []Option) (*settings, error) {
	s := &settings{}
	for _, opt := range opts {
		if opt != nil {
			opt(s)
		}
	}
	prefix, err := normalizePrefix(s.prefix)
	if err != nil {
		return nil, fmt.Errorf("conf: %w", err)
	}
	s.prefix = prefix
	if s.lookup == nil {
		s.lookup = os.LookupEnv
		s.keys = processKeys
		s.fromProcess = true
	}
	if s.decoders == nil {
		s.decoders = map[reflect.Type]decoderFunc{}
	}
	for t, fn := range s.decoders {
		if fn == nil {
			return nil, fmt.Errorf("conf: nil decoder for %s", t)
		}
	}
	return s, nil
}

// Prefix sets the segment added in front of every relative variable name.
// "orders" and "ORDERS" both become ORDERS. Hyphens become underscores.
// The prefix is not split on camel case, so pass "orders", not "orderService".
//
// Each field then adds its path in UPPER_SNAKE_CASE. DB.URL becomes DB_URL.
// A field name splits on changes in case. Well-known acronyms stay whole:
// HTTPServer becomes HTTP_SERVER and DBURL becomes DB_URL. Override one
// segment with env:"NAME". An absolute name (env:"/NAME") ignores the prefix.
func Prefix(prefix string) Option {
	return func(s *settings) { s.prefix = prefix }
}

// FromMap loads from m instead of the process environment.
// The map must not be mutated until Load returns. A nil map is empty.
// Strict mode treats every unused key as unknown.
func FromMap(m map[string]string) Option {
	return func(s *settings) {
		if m == nil {
			m = map[string]string{}
		}
		s.lookup = func(key string) (string, bool) {
			v, ok := m[key]
			return v, ok
		}
		s.keys = func() []string {
			keys := make([]string, 0, len(m))
			for k := range m {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			return keys
		}
		s.fromProcess = false
	}
}

// FromLookup loads through fn instead of the process environment.
// fn is called for each known variable. Strict mode cannot see typos through
// a lookup function, because the function does not list every key; use FromMap
// when tests need unknown-variable checks.
func FromLookup(fn LookupFunc) Option {
	return func(s *settings) {
		s.lookup = fn
		s.keys = nil
		s.fromProcess = false
	}
}

// Strict reports variables that were not consumed.
// With a prefix, only variables equal to the prefix or starting with
// PREFIX_ are checked, which is safe against the process environment.
// Without a prefix, the process environment is rejected (it is full of
// unrelated variables) and FromMap reports every unused key.
func Strict() Option {
	return func(s *settings) { s.strict = true }
}

// WithDecoder registers fn for values of type T, including defined types.
// The decoder wins over built-in parsing and over TextUnmarshaler.
// Register a pointer type only when the field itself is that pointer type;
// a decoder for T is used for *T automatically.
func WithDecoder[T any](fn func(string) (T, error)) Option {
	return func(s *settings) {
		if s.decoders == nil {
			s.decoders = map[reflect.Type]decoderFunc{}
		}
		typ := reflect.TypeOf((*T)(nil)).Elem()
		s.decoders[typ] = func(text string) (any, error) {
			if fn == nil {
				return nil, fmt.Errorf("nil decoder for %s", typ)
			}
			v, err := fn(text)
			if err != nil {
				return nil, err
			}
			return v, nil
		}
	}
}

func processKeys() []string {
	env := os.Environ()
	keys := make([]string, 0, len(env))
	for _, entry := range env {
		k, _, _ := strings.Cut(entry, "=")
		if k != "" {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}
