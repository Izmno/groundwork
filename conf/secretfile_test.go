package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestSecretFileTrimsTrailingNewlines checks the documented file rule.
// Trailing CR and LF bytes are removed. Every other byte, including spaces,
// tabs, and newlines that are not at the end, is kept.
func TestSecretFileTrimsTrailingNewlines(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		body string
		want string
	}{
		{name: "no newline", body: "top", want: "top"},
		{name: "trailing lf", body: "top\n", want: "top"},
		{name: "trailing crlf", body: "top\r\n", want: "top"},
		{name: "trailing cr", body: "top\r", want: "top"},
		{name: "repeated trailing newlines", body: "top\n\r\n\n", want: "top"},
		{name: "leading space", body: "  top\n", want: "  top"},
		{name: "trailing space", body: "top \n", want: "top "},
		{name: "space after newline", body: "top\n ", want: "top\n "},
		{name: "internal newline", body: "a\nb\n", want: "a\nb"},
		{name: "only newlines", body: "\r\n", want: ""},
		{name: "spaces and tab", body: " \t \n", want: " \t "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			path := writeSecretFile(t, "token", tc.body)
			type config struct {
				Token string `conf:"secret"`
			}
			cfg, err := Load[config](FromMap(map[string]string{
				"TOKEN_FILE": " \t" + path + "\n",
			}))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Token != tc.want {
				t.Fatalf("token = %q, want %q", cfg.Token, tc.want)
			}
		})
	}
}

func TestSecretFileEmptyAfterTrim(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string `conf:"secret,notempty"`
	}
	t.Run("newlines only", func(t *testing.T) {
		t.Parallel()
		path := writeSecretFile(t, "empty", "\n\r\n")
		_, err := Load[config](Prefix("APP"), FromMap(map[string]string{
			"APP_TOKEN_FILE": path,
		}))
		const want = "conf: 1 problem\n  - APP_TOKEN (Token): value is empty"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
		ps := Problems(err)
		if len(ps) != 1 || !ps[0].Secret || ps[0].Value != "" {
			t.Fatalf("problem = %#v", ps)
		}
	})
	t.Run("spaces are not empty", func(t *testing.T) {
		t.Parallel()
		path := writeSecretFile(t, "spaces", " \n")
		cfg, err := Load[config](FromMap(map[string]string{"TOKEN_FILE": path}))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Token != " " {
			t.Fatalf("token = %q", cfg.Token)
		}
	})
}

func TestSecretFileErrors(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string `conf:"required,secret,notempty"`
	}
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing")
	unreadable := writeSecretFile(t, "locked", secretAlpha+"\n")
	if err := os.Chmod(unreadable, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o600) })
	if _, err := os.ReadFile(unreadable); err == nil {
		t.Fatal("chmod did not make the file unreadable")
	}
	asDir := filepath.Join(dir, "dir")
	if err := os.Mkdir(asDir, 0o755); err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		path    string
		snippet string
	}{
		{name: "missing", path: missing, snippet: "no such file"},
		{name: "unreadable", path: unreadable, snippet: "permission denied"},
		{name: "directory", path: asDir, snippet: "directory"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load[config](Prefix("APP"), FromMap(map[string]string{
				"APP_TOKEN_FILE": tc.path,
			}))
			ps := Problems(err)
			if len(ps) != 1 {
				t.Fatalf("want one file error, got\n%v", err)
			}
			p := ps[0]
			if p.Op != OpFile || p.Env != "APP_TOKEN_FILE" || p.Path != "Token" || !p.Secret || p.Value != "" {
				t.Fatalf("problem = %#v", p)
			}
			if !strings.Contains(p.Msg, "cannot read") || !strings.Contains(p.Msg, tc.path) || !strings.Contains(p.Msg, tc.snippet) {
				t.Fatalf("message = %q", p.Msg)
			}
			if strings.Contains(err.Error(), "required") || strings.Contains(err.Error(), "value is empty") {
				t.Fatalf("file error was joined with another problem:\n%v", err)
			}
			assertSecretHidden(t, secretAlpha, err, p)
		})
	}

	t.Run("blank", func(t *testing.T) {
		t.Parallel()
		for _, path := range []string{"", "  ", " \t\n "} {
			_, err := Load[config](FromMap(map[string]string{"TOKEN_FILE": path}))
			const want = "conf: 1 problem\n  - TOKEN_FILE (Token): TOKEN_FILE is empty"
			if err == nil || err.Error() != want {
				t.Fatalf("path %q error =\n%v\nwant\n%s", path, err, want)
			}
		}
	})
}

func TestSecretVariableWinsOverFile(t *testing.T) {
	t.Parallel()
	body := writeSecretFile(t, "body", "from-file\n")
	missing := filepath.Join(t.TempDir(), "missing")
	locked := writeSecretFile(t, "locked", secretAlpha+"\n")
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })

	type config struct {
		Token string `conf:"secret"`
	}
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "value wins",
			env:  map[string]string{"TOKEN": "from-env", "TOKEN_FILE": body},
			want: "from-env",
		},
		{
			name: "empty value wins and the file is not read",
			env:  map[string]string{"TOKEN": "", "TOKEN_FILE": missing},
			want: "",
		},
		{
			name: "whitespace value wins",
			env:  map[string]string{"TOKEN": " ", "TOKEN_FILE": body},
			want: " ",
		},
		{
			name: "unreadable file is ignored when the variable is set",
			env:  map[string]string{"TOKEN": "from-env", "TOKEN_FILE": locked},
			want: "from-env",
		},
		{
			name: "file is used when the variable is unset",
			env:  map[string]string{"TOKEN_FILE": body},
			want: "from-file",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			cfg, err := Load[config](FromMap(tc.env))
			if err != nil {
				t.Fatal(err)
			}
			if cfg.Token != tc.want {
				t.Fatalf("token = %q, want %q", cfg.Token, tc.want)
			}
		})
	}
}

func TestPlainFieldIgnoresSecretFile(t *testing.T) {
	t.Parallel()
	path := writeSecretFile(t, "token", secretAlpha+"\n")
	type config struct {
		Token string
	}
	cfg, err := Load[config](FromMap(map[string]string{"TOKEN_FILE": path}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "" {
		t.Fatalf("token = %q", cfg.Token)
	}
}

func writeSecretFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
