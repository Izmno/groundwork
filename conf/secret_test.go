package conf

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	secretAlpha = "s3cr3t-alpha"
	secretBeta  = "s3cr3t-beta"
)

// rejectText returns its input in the error so a test can prove conf dropped it.
type rejectText struct{}

func (rejectText) UnmarshalText(b []byte) error {
	return fmt.Errorf("rejected %q", b)
}

// assertSecretHidden fails when secret appears in the Error, String, or Format
// output of any value. Verbs cover the error interface and the struct dump.
func assertSecretHidden(t *testing.T, secret string, values ...any) {
	t.Helper()
	if secret == "" || secret == SecretMask {
		t.Fatal("bad secret sentinel")
	}
	verbs := []string{"%v", "%s", "%q", "%+v", "%#v"}
	for _, value := range values {
		for _, verb := range verbs {
			out := fmt.Sprintf(verb, value)
			if strings.Contains(out, secret) {
				t.Errorf("%s leaked the secret:\n%s", verb, out)
			}
		}
	}
}

func TestSecretParseErrorsHideTheValue(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	filePath := filepath.Join(dir, "wait")
	if err := os.WriteFile(filePath, []byte(secretAlpha+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name string
		load func() error
	}{
		{
			name: "int",
			load: func() error {
				type config struct {
					N int `conf:"secret"`
				}
				_, err := Load[config](FromMap(map[string]string{"N": secretAlpha}))
				return err
			},
		},
		{
			name: "text",
			load: func() error {
				type config struct {
					Name rejectText `conf:"secret"`
				}
				_, err := Load[config](FromMap(map[string]string{"NAME": secretAlpha}))
				return err
			},
		},
		{
			name: "slice element",
			load: func() error {
				type config struct {
					Ns []int `conf:"secret"`
				}
				_, err := Load[config](FromMap(map[string]string{"NS": "1," + secretAlpha}))
				return err
			},
		},
		{
			name: "map value",
			load: func() error {
				type config struct {
					M map[string]int `conf:"secret"`
				}
				_, err := Load[config](FromMap(map[string]string{"M": "bad:" + secretAlpha}))
				return err
			},
		},
		{
			name: "default",
			load: func() error {
				type config struct {
					Wait time.Duration `conf:"secret" default:"s3cr3t-alpha"`
				}
				_, err := Load[config](FromMap(nil))
				return err
			},
		},
		{
			name: "file",
			load: func() error {
				type config struct {
					Wait time.Duration `conf:"secret"`
				}
				_, err := Load[config](FromMap(map[string]string{"WAIT_FILE": filePath}))
				return err
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.load()
			ps := Problems(err)
			if len(ps) != 1 {
				t.Fatalf("problems = %#v\n%v", ps, err)
			}
			p := ps[0]
			if p.Op != OpParse || !p.Secret || p.Value != SecretMask || p.Err != nil {
				t.Fatalf("problem = %#v", p)
			}
			if strings.Contains(p.Msg, secretAlpha) {
				t.Fatalf("message = %q", p.Msg)
			}
			assertSecretHidden(t, secretAlpha, err, p, fmt.Errorf("load: %w", err))
		})
	}
}

func TestSecretParseErrorLeavesPlainValuesVisible(t *testing.T) {
	t.Parallel()
	type config struct {
		Token int `conf:"secret"`
		Plain int
	}
	_, err := Load[config](FromMap(map[string]string{
		"TOKEN": secretAlpha,
		"PLAIN": "nope-plain",
	}))
	ps := Problems(err)
	if len(ps) != 2 {
		t.Fatalf("%v", err)
	}
	if ps[0].Env != "TOKEN" || !ps[0].Secret || ps[0].Value != SecretMask || ps[0].Err != nil {
		t.Fatalf("secret problem = %#v", ps[0])
	}
	if ps[1].Env != "PLAIN" || ps[1].Secret || ps[1].Value != "nope-plain" || ps[1].Err == nil {
		t.Fatalf("plain problem = %#v", ps[1])
	}
	if !strings.Contains(err.Error(), "nope-plain") {
		t.Fatalf("plain value should stay visible: %v", err)
	}
	assertSecretHidden(t, secretAlpha, err, ps[0], ps[1], fmt.Errorf("load: %w", err))
}

func TestSecretExplainMasksEverySource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte(secretAlpha+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	type config struct {
		Token string   `conf:"secret"`
		Items []string `conf:"secret"`
		Note  string
	}

	t.Run("env", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{
			"TOKEN": secretAlpha,
			"ITEMS": "kept," + secretAlpha,
			"NOTE":  "visible",
		}
		cfg, err := Load[config](FromMap(env))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Token != secretAlpha || len(cfg.Items) != 2 || cfg.Items[1] != secretAlpha {
			t.Fatalf("loaded value changed: %#v", cfg)
		}
		text, err := Explain(cfg, FromMap(env))
		if err != nil {
			t.Fatal(err)
		}
		bindings, err := Inspect(cfg, FromMap(env))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "[env]") || !strings.Contains(text, SecretMask) || !strings.Contains(text, "visible") {
			t.Fatalf("explain =\n%s", text)
		}
		assertSecretHidden(t, secretAlpha, text, bindings)
	})

	t.Run("file", func(t *testing.T) {
		t.Parallel()
		env := map[string]string{"TOKEN_FILE": path}
		cfg, err := Load[config](FromMap(env))
		if err != nil {
			t.Fatal(err)
		}
		text, err := Explain(cfg, FromMap(env))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "[file] TOKEN (Token) = "+SecretMask) {
			t.Fatalf("explain =\n%s", text)
		}
		assertSecretHidden(t, secretAlpha, text)
	})

	t.Run("code", func(t *testing.T) {
		t.Parallel()
		cfg := config{Token: secretAlpha, Note: "visible"}
		if err := LoadInto(&cfg, FromMap(nil)); err != nil {
			t.Fatal(err)
		}
		text, err := Explain(cfg, FromMap(nil))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(text, "[code] TOKEN (Token) = "+SecretMask) || !strings.Contains(text, "visible") {
			t.Fatalf("explain =\n%s", text)
		}
		assertSecretHidden(t, secretAlpha, text)
	})
}

func TestSecretDefaultsStayOutOfGeneratedDocs(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string `conf:"secret" default:"s3cr3t-alpha" desc:"API token"`
		Key   string `conf:"required,secret" default:"s3cr3t-beta" desc:"Signing key"`
		Port  int    `default:"8080" desc:"HTTP port"`
	}
	md, err := Markdown[config](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	dotenv, err := DotEnv[config](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(md, SecretMask) || !strings.Contains(md, "`8080`") {
		t.Fatalf("markdown =\n%s", md)
	}
	if !strings.Contains(dotenv, "# type: string secret") || !strings.Contains(dotenv, "APP_PORT=8080") {
		t.Fatalf("dotenv =\n%s", dotenv)
	}
	if strings.Contains(dotenv, "APP_TOKEN="+secretAlpha) || strings.Contains(dotenv, "APP_KEY="+secretBeta) {
		t.Fatalf("dotenv published a secret default:\n%s", dotenv)
	}

	cfg, err := Load[config](Prefix("APP"), FromMap(nil))
	ps := Problems(err)
	if len(ps) != 1 || ps[0].Op != OpRequired || ps[0].Env != "APP_KEY" {
		t.Fatalf("%v", err)
	}
	text, explainErr := Explain(cfg, Prefix("APP"), FromMap(nil))
	if explainErr != nil {
		t.Fatal(explainErr)
	}
	if !strings.Contains(text, SecretMask) {
		t.Fatalf("explain =\n%s", text)
	}
	assertSecretHidden(t, secretAlpha, err, ps[0], md, dotenv, text)
	assertSecretHidden(t, secretBeta, err, ps[0], md, dotenv, text)
}
