package conf_test

import (
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Izmno/groundwork/conf"
)

func TestExplainSources(t *testing.T) {
	t.Parallel()
	type config struct {
		Port  int    `default:"8080" desc:"HTTP port"`
		Name  string `env:"NAME"`
		Token string `conf:"secret" default:"hidden"`
		Note  string
	}
	cfg := config{Note: "from-code"}
	env := map[string]string{"APP_NAME": "orders"}
	if err := conf.LoadInto(&cfg, conf.Prefix("APP"), conf.FromMap(env)); err != nil {
		t.Fatal(err)
	}
	bindings, err := conf.Inspect(cfg, conf.Prefix("APP"), conf.FromMap(env))
	if err != nil {
		t.Fatal(err)
	}
	byEnv := map[string]conf.Binding{}
	for _, b := range bindings {
		byEnv[b.Env] = b
	}
	if byEnv["APP_PORT"].Source != conf.SourceDefault || byEnv["APP_PORT"].Value != "8080" {
		t.Fatalf("port %#v", byEnv["APP_PORT"])
	}
	if byEnv["APP_NAME"].Source != conf.SourceEnv || byEnv["APP_NAME"].Value != `"orders"` {
		t.Fatalf("name %#v", byEnv["APP_NAME"])
	}
	if byEnv["APP_TOKEN"].Source != conf.SourceDefault || byEnv["APP_TOKEN"].Value != conf.SecretMask {
		t.Fatalf("token %#v", byEnv["APP_TOKEN"])
	}
	if strings.Contains(byEnv["APP_TOKEN"].Value, "hidden") {
		t.Fatal("secret default leaked")
	}
	if byEnv["APP_NOTE"].Source != conf.SourceCode || byEnv["APP_NOTE"].Value != `"from-code"` {
		t.Fatalf("note %#v", byEnv["APP_NOTE"])
	}

	text, err := conf.Explain(&cfg, conf.Prefix("APP"), conf.FromMap(env))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"[default] APP_PORT (Port) = 8080",
		`[env] APP_NAME (Name) = "orders"`,
		"[default] APP_TOKEN (Token) = " + conf.SecretMask,
		`[code] APP_NOTE (Note) = "from-code"`,
	}, "\n")
	if text != want {
		t.Fatalf("explain =\n%s\nwant\n%s", text, want)
	}
}

func TestMarkdownAndDotEnv(t *testing.T) {
	t.Parallel()
	type config struct {
		Port  int           `default:"8080" desc:"HTTP port" conf:"required"`
		Wait  time.Duration `desc:"Optional wait"`
		Name  string        `conf:"required"`
		Blank string        `default:""`
		Token string        `conf:"secret" default:"hide-me" desc:"API token"`
		Key   string        `conf:"required,secret" default:"nope" desc:"Required key"`
	}
	md, err := conf.Markdown[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "`APP_PORT`") || !strings.Contains(md, "HTTP port") || !strings.Contains(md, "`8080`") {
		t.Fatal(md)
	}
	if strings.Contains(md, "hide-me") || strings.Contains(md, "nope") || !strings.Contains(md, conf.SecretMask) {
		t.Fatalf("markdown leaked a secret:\n%s", md)
	}
	env, err := conf.DotEnv[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	want := strings.Join([]string{
		"# HTTP port",
		"# type: int required",
		"APP_PORT=8080",
		"",
		"# Optional wait",
		"# type: duration (e.g. 300ms)",
		"# APP_WAIT=",
		"",
		"# type: string required",
		"APP_NAME=",
		"",
		"# type: string",
		"APP_BLANK=",
		"",
		"# API token",
		"# type: string secret",
		"# APP_TOKEN_FILE is a path to a file. Trailing newlines are removed. APP_TOKEN wins when both are set, even if APP_TOKEN is empty.",
		"# APP_TOKEN=",
		"# APP_TOKEN_FILE=",
		"",
		"# Required key",
		"# type: string required secret",
		"# APP_KEY_FILE is a path to a file. Trailing newlines are removed. APP_KEY wins when both are set, even if APP_KEY is empty.",
		"APP_KEY=",
		"# APP_KEY_FILE=",
		"",
	}, "\n")
	if env != want {
		t.Fatalf("dotenv =\n%s\nwant\n%s", env, want)
	}
}

// TestDotEnvOptionalNonStringLoads renders a sample that includes optional
// slog.Level and time.Duration fields, parses it the way a dotenv loader
// would, and loads that map with FromMap. Those fields used to be written as
// NAME=, which is present but empty, and conf rejected the empty text.
func TestDotEnvOptionalNonStringLoads(t *testing.T) {
	t.Parallel()
	type config struct {
		Level slog.Level    `desc:"Log verbosity"`
		Wait  time.Duration `desc:"Startup wait"`
		Grace time.Duration `conf:"secret" default:"5s" desc:"Drain grace"`
		Port  int           `default:"8080" desc:"HTTP port"`
		Name  string        `conf:"required" desc:"Service name"`
		Token string        `conf:"secret" default:"hide-me" desc:"API token"`
	}
	out, err := conf.DotEnv[config](conf.Prefix("X"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "hide-me") || strings.Contains(out, "5s") {
		t.Fatalf("secret default leaked:\n%s", out)
	}
	env := parseDotEnv(out)
	cfg, err := conf.Load[config](conf.Prefix("X"), conf.FromMap(env))
	if err != nil {
		t.Fatalf("DotEnv output failed to load:\n%s\nparsed %#v\nerr: %v", out, env, err)
	}
	if cfg.Level != slog.LevelInfo {
		t.Fatalf("Level = %v, want the unset zero value", cfg.Level)
	}
	if cfg.Wait != 0 {
		t.Fatalf("Wait = %s, want the unset zero value", cfg.Wait)
	}
	if cfg.Grace != 5*time.Second {
		t.Fatalf("Grace = %s, want the secret default", cfg.Grace)
	}
	if cfg.Port != 8080 {
		t.Fatalf("Port = %d, want the published default", cfg.Port)
	}
	if cfg.Name != "" {
		t.Fatalf("Name = %q, want the empty required value", cfg.Name)
	}
	if cfg.Token != "hide-me" {
		t.Fatalf("Token = %q, want the secret default", cfg.Token)
	}
	want := strings.Join([]string{
		"# Log verbosity",
		"# type: log level (DEBUG, INFO, WARN, ERROR, or an integer)",
		"# X_LEVEL=",
		"",
		"# Startup wait",
		"# type: duration (e.g. 300ms)",
		"# X_WAIT=",
		"",
		"# Drain grace",
		"# type: duration (e.g. 300ms) secret",
		"# X_GRACE_FILE is a path to a file. Trailing newlines are removed. X_GRACE wins when both are set, even if X_GRACE is empty.",
		"# X_GRACE=",
		"# X_GRACE_FILE=",
		"",
		"# HTTP port",
		"# type: int",
		"X_PORT=8080",
		"",
		"# Service name",
		"# type: string required",
		"X_NAME=",
		"",
		"# API token",
		"# type: string secret",
		"# X_TOKEN_FILE is a path to a file. Trailing newlines are removed. X_TOKEN wins when both are set, even if X_TOKEN is empty.",
		"# X_TOKEN=",
		"# X_TOKEN_FILE=",
		"",
	}, "\n")
	if out != want {
		t.Fatalf("dotenv =\n%s\nwant\n%s", out, want)
	}
}

// parseDotEnv reads KEY=VALUE lines the way a dotenv loader does.
// Blank lines and full-line comments are ignored. An empty value is kept:
// a present empty variable is not the same as an unset one.
func parseDotEnv(text string) map[string]string {
	env := map[string]string{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		line = strings.TrimPrefix(line, "export ")
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		env[key] = val
	}
	return env
}

func TestDescribeZeroValueLevel(t *testing.T) {
	t.Parallel()
	type config struct {
		Tags []string `sep:","`
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{"TAGS": "a,b"}))
	if err != nil {
		t.Fatal(err)
	}
	text, err := conf.Explain(cfg, conf.FromMap(map[string]string{"TAGS": "a,b"}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, `["a", "b"]`) {
		t.Fatal(text)
	}
}

func TestBuiltinTypeNames(t *testing.T) {
	t.Parallel()
	type label string
	type delay time.Duration
	type config struct {
		S      string
		Label  label
		Delay  delay
		B      bool
		I      int
		I8     int8
		I64    int64
		U      uint
		U16    uint16
		UP     uintptr
		F      float64
		F32    float32
		D      time.Duration
		DP     *time.Duration
		T      time.Time
		URL    url.URL
		UPtr   *url.URL
		Level  slog.Level
		SS     []string
		IS     []int `sep:";"`
		Dur    []time.Duration
		M      map[string]int
		MI     map[int]string `kv:"="`
		Both   map[string]int `sep:";" kv:"="`
		MS     map[string][]string
		P      *int
		PS     *string
		PSList *[]string
		Text   texty
		Color  color
		Ch     chan int
	}
	got := describeTypes[config](t, conf.WithDecoder[color](func(string) (color, error) {
		return "", nil
	}))
	// A defined duration is not time.Duration. conf parses it as an integer,
	// so the docs must not call it a duration.
	want := map[string]string{
		"S":      "string",
		"Label":  "string",
		"Delay":  "int64",
		"B":      "bool",
		"I":      "int",
		"I8":     "int8",
		"I64":    "int64",
		"U":      "uint",
		"U16":    "uint16",
		"UP":     "uintptr",
		"F":      "float64",
		"F32":    "float32",
		"D":      "duration (e.g. 300ms)",
		"DP":     "duration (e.g. 300ms)",
		"T":      "time (RFC3339)",
		"URL":    "url",
		"UPtr":   "url",
		"Level":  "log level (DEBUG, INFO, WARN, ERROR, or an integer)",
		"SS":     `list of string separated by ","`,
		"IS":     `list of int separated by ";"`,
		"Dur":    `list of duration (e.g. 300ms) separated by ","`,
		"M":      `map of string to int separated by "," and ":"`,
		"MI":     `map of int to string separated by "," and "="`,
		"Both":   `map of string to int separated by ";" and "="`,
		"MS":     `map of string to list of string separated by "," and ":"`,
		"P":      "int",
		"PS":     "string",
		"PSList": `list of string separated by ","`,
		"Text":   "text",
		"Color":  "text",
		"Ch":     "chan int",
	}
	for path, name := range want {
		if got[path] != name {
			t.Errorf("%s type = %q, want %q", path, got[path], name)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("fields = %#v", got)
	}

	bindings, err := conf.Inspect(config{}, conf.WithDecoder[color](func(string) (color, error) {
		return "", nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	for _, b := range bindings {
		if b.Type != want[b.Path] {
			t.Errorf("Inspect %s type = %q, want %q", b.Path, b.Type, want[b.Path])
		}
	}
}

type timeOfDay struct{}

func (timeOfDay) ConfType() string { return "HH:MM" }

func (timeOfDay) UnmarshalText([]byte) error { return nil }

type exportMode string

func (exportMode) ConfType() string { return "json|text" }

type hintedPort int

func (*hintedPort) ConfType() string { return "port" }

type blankHint string

func (blankHint) ConfType() string { return " \n\t " }

type spacedHint string

func (spacedHint) ConfType() string { return " json | text \n" }

type hostList []string

func (hostList) ConfType() string { return "host list" }

type hintEmbed struct{}

func (hintEmbed) ConfType() string { return "embedded hint" }

type hintHost struct{ hintEmbed }

func (*hintHost) UnmarshalText([]byte) error { return nil }

type painted string

func (painted) ConfType() string { return "red|blue" }

func TestSecretFileInGeneratedDocs(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string `conf:"secret" desc:"API token"`
		Key   string `conf:"required,secret" env:"/API_KEY" desc:"Required key"`
		Plain string `desc:"Visible"`
	}
	fields, err := conf.Describe[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	byEnv := map[string]conf.Field{}
	for _, f := range fields {
		byEnv[f.Env] = f
	}
	if byEnv["APP_TOKEN"].File != "APP_TOKEN_FILE" || !byEnv["APP_TOKEN"].Secret {
		t.Fatalf("token %#v", byEnv["APP_TOKEN"])
	}
	if byEnv["API_KEY"].File != "API_KEY_FILE" {
		t.Fatalf("absolute secret file = %q", byEnv["API_KEY"].File)
	}
	if byEnv["APP_PLAIN"].File != "" || byEnv["APP_PLAIN"].Secret {
		t.Fatalf("plain %#v", byEnv["APP_PLAIN"])
	}

	md, err := conf.Markdown[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	wantMD := strings.Join([]string{
		"| Variable | Type | Required | Not empty | Secret | Default | Description |",
		"| --- | --- | --- | --- | --- | --- | --- |",
		"| `APP_TOKEN` or `APP_TOKEN_FILE` | `string` |  |  | yes |  | API token |",
		"| `API_KEY` or `API_KEY_FILE` | `string` | yes |  | yes |  | Required key |",
		"| `APP_PLAIN` | `string` |  |  |  |  | Visible |",
		"",
		"A secret may be set with the variable or with the variable plus `_FILE`, a path to a file. Trailing newlines are removed. When both are set, the variable wins, even if it is empty.",
		"",
	}, "\n")
	if md != wantMD {
		t.Fatalf("markdown =\n%s\nwant\n%s", md, wantMD)
	}
	if strings.Contains(md, "APP_PLAIN_FILE") {
		t.Fatalf("non-secret gained a file variable:\n%s", md)
	}

	out, err := conf.DotEnv[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := strings.Join([]string{
		"# API token",
		"# type: string secret",
		"# APP_TOKEN_FILE is a path to a file. Trailing newlines are removed. APP_TOKEN wins when both are set, even if APP_TOKEN is empty.",
		"# APP_TOKEN=",
		"# APP_TOKEN_FILE=",
		"",
		"# Required key",
		"# type: string required secret",
		"# API_KEY_FILE is a path to a file. Trailing newlines are removed. API_KEY wins when both are set, even if API_KEY is empty.",
		"API_KEY=",
		"# API_KEY_FILE=",
		"",
		"# Visible",
		"# type: string",
		"# APP_PLAIN=",
		"",
	}, "\n")
	if out != wantEnv {
		t.Fatalf("dotenv =\n%s\nwant\n%s", out, wantEnv)
	}
	parsed := parseDotEnv(out)
	if _, ok := parsed["APP_TOKEN"]; ok {
		t.Fatal("optional secret was active in the sample")
	}
	if _, ok := parsed["APP_TOKEN_FILE"]; ok {
		t.Fatal("APP_TOKEN_FILE was active in the sample")
	}
	if _, ok := parsed["API_KEY_FILE"]; ok {
		t.Fatal("API_KEY_FILE was active in the sample")
	}
	if value, ok := parsed["API_KEY"]; !ok || value != "" {
		t.Fatalf("required secret sample = %#v", parsed)
	}

	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("s3cret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	loaded, err := conf.Load[config](conf.Prefix("APP"), conf.FromMap(map[string]string{
		byEnv["APP_TOKEN"].File: path,
		"API_KEY":               "present",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Token != "s3cret" {
		t.Fatalf("Token = %q, want the file named by Field.File", loaded.Token)
	}
	// An empty variable wins, including over the file the docs mention.
	emptyWins, err := conf.Load[config](conf.Prefix("APP"), conf.FromMap(map[string]string{
		"APP_TOKEN":      "",
		"APP_TOKEN_FILE": path,
		"API_KEY":        "present",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if emptyWins.Token != "" {
		t.Fatalf("Token = %q, want the empty variable to win", emptyWins.Token)
	}
}

func TestConfTypeName(t *testing.T) {
	t.Parallel()
	type config struct {
		Open    timeOfDay
		OpenPtr *timeOfDay
		Mode    exportMode
		Modes   []exportMode
		ByMode  map[exportMode]int
		Port    hintedPort
		PortPtr *hintedPort
		Blank   blankHint
		Spaced  spacedHint
		Hosts   hostList
		When    hintHost
		Color   painted
	}
	got := describeTypes[config](t, conf.WithDecoder[painted](func(string) (painted, error) {
		return "", nil
	}))
	want := map[string]string{
		"Open":    "HH:MM",
		"OpenPtr": "HH:MM",
		"Mode":    "json|text",
		"Modes":   `list of json|text separated by ","`,
		"ByMode":  `map of json|text to int separated by "," and ":"`,
		"Port":    "port",
		"PortPtr": "port",
		"Blank":   "string",
		"Spaced":  "json | text",
		"Hosts":   "host list",
		"When":    "embedded hint",
		"Color":   "red|blue",
	}
	for path, name := range want {
		if got[path] != name {
			t.Errorf("%s type = %q, want %q", path, got[path], name)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("fields = %#v", got)
	}

	md, err := conf.Markdown[config]()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "`json\\|text`") || !strings.Contains(md, "`red\\|blue`") {
		t.Fatalf("markdown did not escape type hints:\n%s", md)
	}
	if strings.Contains(md, "exportMode") || strings.Contains(md, "timeOfDay") || strings.Contains(md, "hintHost") {
		t.Fatalf("markdown kept a Go type name:\n%s", md)
	}
}

func describeTypes[T any](t *testing.T, opts ...conf.Option) map[string]string {
	t.Helper()
	fields, err := conf.Describe[T](opts...)
	if err != nil {
		t.Fatal(err)
	}
	out := make(map[string]string, len(fields))
	for _, f := range fields {
		out[f.Path] = f.Type
	}
	return out
}
