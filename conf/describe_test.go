package conf_test

import (
	"log/slog"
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
		Port  int    `default:"8080" desc:"HTTP port" conf:"required"`
		Token string `conf:"secret" default:"hide-me" desc:"API token"`
	}
	md, err := conf.Markdown[config](conf.Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, "`APP_PORT`") || !strings.Contains(md, "HTTP port") || !strings.Contains(md, "`8080`") {
		t.Fatal(md)
	}
	if strings.Contains(md, "hide-me") || !strings.Contains(md, conf.SecretMask) {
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
		"# API token",
		"# type: string secret",
		"APP_TOKEN=",
		"",
	}, "\n")
	if env != want {
		t.Fatalf("dotenv =\n%s\nwant\n%s", env, want)
	}
}

// TestDotEnvOptionalNonStringLoads is a regression for a copied .env.example
// that fills in only the required values. Optional non-string variables used
// to be written as NAME=, which a dotenv loader treats as set to empty, and
// conf then rejects for types such as slog.Level and time.Duration.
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
		"# type: slog.Level",
		"# X_LEVEL=",
		"",
		"# Startup wait",
		"# type: time.Duration",
		"# X_WAIT=",
		"",
		"# Drain grace",
		"# type: time.Duration secret",
		"# X_GRACE=",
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
		"# X_TOKEN=",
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
