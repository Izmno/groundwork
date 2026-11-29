package conf_test

import (
	"strings"
	"testing"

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
