// Package conf loads environment variables into a Go struct.
//
//	type Config struct {
//		Port     int           `default:"8080"`
//		LogLevel slog.Level    `default:"info"`
//		Timeout  time.Duration `default:"5s"`
//		DB       struct {
//			URL string `conf:"required,secret"`
//		}
//	}
//	// A set ORDERS_PORT overrides the default. ORDERS_DB_URL is required.
//	cfg, err := conf.Load[Config](conf.Prefix("orders"))
//	if err != nil {
//		log.Fatal(err)
//	}
//
// ORDERS_DB_URL is required. When it is unset, Load returns:
//
//	conf: 1 problem
//	  - ORDERS_DB_URL (DB.URL): required variable is not set
//
// Setting ORDERS_PORT=9090 and ORDERS_DB_URL=postgres://db/orders yields port 9090,
// log level INFO, a timeout of 5s, and that URL. The log level and the timeout
// keep their defaults.
//
// # Names
//
// The variable name is the prefix plus the field path, in UPPER_SNAKE_CASE.
// Prefix("orders") and the field DB.URL become ORDERS_DB_URL.
//
// env:"NAME" replaces this field's segment. Parents and the prefix stay.
// env:"/NAME" uses NAME exactly, with no prefix and no parents.
//
// The prefix is uppercased and hyphens become underscores. Pass "orders" or
// "ORDERS", not a multi-word name such as "orderService".
//
// # Tags
//
// The env tag is only the variable name. The conf tag is only behavior.
// Keeping them apart leaves room for more behavior flags later.
//
//	env:"NAME"     replace this field's own segment; parents and the prefix stay
//	env:"/NAME"    use NAME exactly, with no prefix and no parents
//	env:"-"        ignore the field and its children
//	env:",inline"  flatten a nested struct: it adds no name segment
//	default:"..."  value used while the field is still at its zero value
//	conf:"required,notempty,secret"
//	desc:"..."     text for Describe, Markdown, and DotEnv
//	sep:","        separator for slices and for map pairs (default ",")
//	kv:":"         separator between a map key and its value (default ":")
//
// An anonymous embedded struct is flattened the same way as env:",inline".
// Give it an env name when its fields should keep a segment.
//
// Unexported fields are ignored. Exported fields of an unexported embedded
// struct are still visible, matching ordinary Go promotion.
//
// # Values
//
// A set variable wins, then default, then the zero value.
//
// required fails when the variable is unset. false, 0, and "" are present
// when the variable is set, so they satisfy required. A default does not.
//
// secret masks the value in errors and in Explain, and also reads NAME_FILE
// when the variable is unset. The file's trailing newlines are removed. When
// both are set, the variable wins, even if it is empty.
//
// Defaults fill fields that are still zero, so a value set in code before
// LoadInto or ApplyDefaults is preserved. There is no way to tell a deliberate
// zero from an unset field; that is the usual Go limitation.
//
// Load reads the process environment. Tests should pass FromMap or FromLookup
// so cases can run in parallel without mutating the process.
//
// Load gathers every problem and returns one error.
//
// # Acronyms
//
// A segment is the Go field name split on camel case. Acronyms stay together
// (HTTPServer -> HTTP_SERVER, ReadHeaderTimeout -> READ_HEADER_TIMEOUT). An
// all-caps run is split only when it is a sequence of well-known acronyms
// such as DB, URL, HTTP, ID, or API (DBURL -> DB_URL). Anything else is left
// intact; set the env tag when the guess is wrong. A trailing plural "s" stays
// on the acronym (IDs -> IDS).
//
// The prefix is not split on camel case.
//
// # Empty values
//
// notempty rejects an empty result. It is valid on a string, a slice, a map,
// or a pointer to one of those, and rejected on every other kind, including a
// struct. A string is empty at length zero. A slice or map is empty when it
// has no elements, whether nil or not. A pointer is empty when it is nil or
// the value it points at is empty. The check uses the value once defaults,
// values set in code, and the environment have been applied. An unset field
// with no other value is empty, so notempty can fail without required.
// required stays a presence check: an empty string satisfies it and fails
// notempty. A non-empty default satisfies notempty and does not satisfy
// required. An empty default does not satisfy notempty.
//
// Whitespace is part of a string, so a string of spaces is not empty. A slice
// or map whose text is only whitespace decodes as no elements. notempty does
// not look inside elements: a slice of one empty string has an element.
//
// On a secret, the variable wins over NAME_FILE even when the variable is
// empty, and the file is not read. A file that is empty after trailing
// newlines are removed is an empty value. A NAME_FILE that is blank or names
// a file that cannot be read is a file error, and notempty is not also
// reported for that field. A value that cannot be parsed is a parse error,
// and notempty is not also reported. The empty problem does not include the
// value. Secret fields are marked secret so callers do not print one.
// ApplyDefaults does not enforce notempty, required, or Validate.
//
// # Types
//
// Supported field types are the basic kinds, time.Duration, time.Time
// (RFC3339, fractional seconds allowed), url.URL and *url.URL, slog.Level,
// slices, maps, pointers, encoding.TextUnmarshaler, and types registered with
// WithDecoder. A defined type otherwise uses its underlying kind. slog.Level's
// zero value is INFO. Level names are case-insensitive and a plain integer is
// accepted.
//
// Describe, Markdown, and DotEnv name those types for an operator.
// time.Duration is "duration (e.g. 300ms)", time.Time is "time (RFC3339)",
// url.URL is "url", and slog.Level is "log level (DEBUG, INFO, WARN, ERROR,
// or an integer)". A slice is "list of ...", a map is "map of ... to ...",
// and the separator from sep or kv is part of the name. A pointer is named
// after the value it points at. A TextUnmarshaler or a WithDecoder type is
// "text" unless it implements [TypeNamer]. ConfType returns the hint to show,
// such as "HH:MM" or "json|text". An empty hint is ignored. ConfType is
// called on the zero value, and a hint on a list or a map replaces the whole
// name.
//
// Slices and maps are comma-separated (a,b and k:v). There is no escape
// syntax; change sep or kv when a value must contain the default separator.
// The sep and kv tags accept any string except empty.
//
// A nil pointer to a struct stays nil when nothing in that subtree is set, has
// a default, or is required. Otherwise Load allocates it.
//
// # Checking the result
//
// Every nested value whose type declares Validate() error is checked. Pointer
// receivers work. A nil pointer is skipped. Embedding promotes Validate to the
// outer type; that promoted method runs once, on the type that declares it.
// When the outer type declares its own Validate, both run. The outer method
// shadows the embedded one for a call on the outer value, and the embedded
// value is still checked. Load collects parse errors, missing required
// variables, empty notempty values, and validation errors in one pass and
// returns a single [*Error].
//
// Name the field a validation problem belongs to with [FieldError]. The
// argument is the Go field name, or a dot path such as "DB.URL", relative
// to the value whose Validate returned it. Load turns that into the full
// variable name, so one method works under any prefix. A single name also
// matches a field promoted from an embedded struct when the match is unique.
//
// errors.Join from Validate is one problem per joined error, with the same
// bullets as a missing or invalid variable. An [*Error] returned from
// Validate is copied as given. Do not put a secret value in the text. If a
// secret string appears anyway, the problem message shows [SecretMask].
// errors.Is and errors.As still reach the original error.
//
// Describe lists the schema. Explain prints the current values and where each
// one came from (env, file, default, code, or unset). Both use the same names
// as Load. Pass the same options, including FromMap, or Explain will look at
// the process environment instead of the map you loaded from.
//
// Markdown and DotEnv render that schema as a table and as a .env.example
// file. For a secret they name the NAME_FILE alternative. NAME_FILE is a
// path. Trailing newlines are removed from the file. When both are set, NAME
// wins, even if NAME is empty. DotEnv leaves NAME_FILE commented out, because
// an empty path is a file error.
//
// Strict reports variables that start with the prefix but match no field, which
// catches typos. Without a prefix, strict mode is only safe with FromMap,
// because the process environment contains many unrelated variables.
package conf
