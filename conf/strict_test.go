package conf

import (
	"fmt"
	"strings"
	"testing"
)

// TestStrictRejectsUnexpectedVariables covers the documented strict rules.
// With a prefix, only the prefix itself and keys that start with PREFIX_ are
// judged, which keeps the process environment usable. Without a prefix,
// FromMap reports every unused key. NAME_FILE is a known key only for a secret.
func TestStrictRejectsUnexpectedVariables(t *testing.T) {
	t.Parallel()
	type config struct {
		Port  int
		Token string `conf:"secret"`
		Name  string `env:"/SERVICE_NAME"`
	}
	known := map[string]string{
		"APP_PORT":     "8080",
		"APP_TOKEN":    "present",
		"SERVICE_NAME": "orders",
	}
	cases := []struct {
		name   string
		prefix string
		extra  map[string]string
		want   string
		leak   string
	}{
		{
			name:   "known keys",
			prefix: "APP",
		},
		{
			name:   "typo suggests the field",
			prefix: "APP",
			extra:  map[string]string{"APP_POR": secretAlpha},
			want:   "conf: 1 problem\n  - APP_POR: unknown variable; did you mean APP_PORT?",
			leak:   secretAlpha,
		},
		{
			name:   "distant name has no suggestion",
			prefix: "APP",
			extra:  map[string]string{"APP_XXXX": secretAlpha},
			want:   "conf: 1 problem\n  - APP_XXXX: unknown variable",
			leak:   secretAlpha,
		},
		{
			name:   "the prefix itself is unexpected",
			prefix: "APP",
			extra:  map[string]string{"APP": "1"},
			want:   "conf: 1 problem\n  - APP: unknown variable",
		},
		{
			name:   "outside the prefix is ignored",
			prefix: "APP",
			extra:  map[string]string{"OTHER": secretAlpha, "APPLICATION": "1", "app_port": "9"},
		},
		{
			name:   "secret file key is known",
			prefix: "APP",
			extra:  map[string]string{"APP_TOKEN_FILE": "/run/secret", "APP_OTHER": secretAlpha},
			want:   "conf: 1 problem\n  - APP_OTHER: unknown variable",
			leak:   secretAlpha,
		},
		{
			name:   "several unknowns are sorted",
			prefix: "APP",
			extra:  map[string]string{"APP_XXXX": "1", "APP_POR": "2"},
			want: strings.Join([]string{
				"conf: 2 problems",
				"  - APP_POR: unknown variable; did you mean APP_PORT?",
				"  - APP_XXXX: unknown variable",
			}, "\n"),
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			env := cloneMap(known)
			for k, v := range tc.extra {
				env[k] = v
			}
			_, err := Load[config](Prefix(tc.prefix), Strict(), FromMap(env))
			if tc.want == "" {
				if err != nil {
					t.Fatal(err)
				}
				return
			}
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error =\n%v\nwant\n%s", err, tc.want)
			}
			if tc.leak != "" {
				assertSecretHidden(t, tc.leak, err, Problems(err))
			}
		})
	}
}

func TestStrictWithoutPrefixReportsEveryUnusedKey(t *testing.T) {
	t.Parallel()
	type config struct {
		Port int
	}
	_, err := Load[config](Strict(), FromMap(map[string]string{
		"PORT":  "1",
		"OTHER": secretAlpha,
		"NOPE":  secretBeta,
	}))
	want := strings.Join([]string{
		"conf: 2 problems",
		"  - NOPE: unknown variable; did you mean PORT?",
		"  - OTHER: unknown variable",
	}, "\n")
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	assertSecretHidden(t, secretAlpha, err)
	assertSecretHidden(t, secretBeta, err)

	cfg, err := Load[config](Strict(), FromMap(map[string]string{"PORT": "8"}))
	if err != nil || cfg.Port != 8 {
		t.Fatalf("cfg=%#v err=%v", cfg, err)
	}
}

func TestStrictNonSecretFileIsUnexpected(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string
	}
	_, err := Load[config](Prefix("APP"), Strict(), FromMap(map[string]string{
		"APP_TOKEN":      "present",
		"APP_TOKEN_FILE": secretAlpha,
	}))
	const want = "conf: 1 problem\n  - APP_TOKEN_FILE: unknown variable"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	assertSecretHidden(t, secretAlpha, err)
}

func TestStrictSuggestionTieBreaksLexicographically(t *testing.T) {
	t.Parallel()
	type config struct {
		AA string
		AB string
	}
	_, err := Load[config](Strict(), FromMap(map[string]string{
		"AA": "1",
		"AB": "2",
		"A":  secretAlpha,
	}))
	const want = "conf: 1 problem\n  - A: unknown variable; did you mean AA?"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	assertSecretHidden(t, secretAlpha, err)
}

func TestStrictUsesTheSameNamesAsLoad(t *testing.T) {
	t.Parallel()
	type inner struct {
		Addr string `conf:"required"`
	}
	type config struct {
		Inner inner  `env:",inline"`
		Skip  string `env:"-"`
	}
	_, err := Load[config](Prefix("my-app"), Strict(), FromMap(map[string]string{
		"MY_APP_INNER_ADDR": "127.0.0.1",
		"MY_APP_SKIP":       "1",
	}))
	want := strings.Join([]string{
		"conf: 3 problems",
		"  - MY_APP_ADDR (Inner.Addr): required variable is not set",
		"  - MY_APP_INNER_ADDR: unknown variable",
		"  - MY_APP_SKIP: unknown variable",
	}, "\n")
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}

	_, err = Load[config](Prefix("my-app"), Strict(), FromMap(map[string]string{
		"MY_APP_ADDR": "127.0.0.1",
	}))
	if err != nil {
		t.Fatal(err)
	}
}

func TestStrictCaseDoesNotMatchThePrefix(t *testing.T) {
	t.Parallel()
	type config struct {
		Port int
	}
	cfg, err := Load[config](Prefix("APP"), Strict(), FromMap(map[string]string{
		"app_port": "9",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 0 {
		t.Fatalf("port = %d", cfg.Port)
	}

	_, err = Load[config](Strict(), FromMap(map[string]string{
		"PORT": "2",
		"port": "9",
	}))
	const want = "conf: 1 problem\n  - port: unknown variable"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

func TestStrictFromLookupCannotListKeys(t *testing.T) {
	t.Parallel()
	type config struct {
		Port int
	}
	_, err := Load[config](Strict(), FromLookup(func(string) (string, bool) {
		return "", false
	}))
	const want = "conf: 1 problem\n  - strict mode needs FromMap or the process environment so variables can be listed"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	ps := Problems(err)
	if len(ps) != 1 || ps[0].Op != OpUnknown || ps[0].Env != "" {
		t.Fatalf("problem = %#v", ps)
	}
}

func TestStrictMissingFileIsNotAnUnknownVariable(t *testing.T) {
	t.Parallel()
	type config struct {
		Token string `conf:"secret"`
	}
	_, err := Load[config](Prefix("APP"), Strict(), FromMap(map[string]string{
		"APP_TOKEN_FILE": "/no/such/groundwork-secret",
	}))
	ps := Problems(err)
	if len(ps) != 1 || ps[0].Op != OpFile || ps[0].Env != "APP_TOKEN_FILE" {
		t.Fatalf("%v", err)
	}
	if strings.Contains(err.Error(), "unknown") {
		t.Fatalf("strict flagged a secret file key:\n%v", err)
	}
}

func TestStrictProcessEnvironment(t *testing.T) {
	type config struct {
		Port int
	}
	t.Setenv("GROUNDWORK_CONF_EDGE_PORT", "1")
	t.Setenv("GROUNDWORK_CONF_EDGE_POR", "2")
	t.Setenv("UNRELATED_FOR_GROUNDWORK_EDGE", secretAlpha)

	_, err := Load[config](Prefix("GROUNDWORK_CONF_EDGE"), Strict())
	const want = "conf: 1 problem\n  - GROUNDWORK_CONF_EDGE_POR: unknown variable; did you mean GROUNDWORK_CONF_EDGE_PORT?"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	assertSecretHidden(t, secretAlpha, err)

	_, err = Load[config](Strict())
	const needPrefix = "conf: 1 problem\n  - strict mode requires a prefix when reading the process environment"
	if err == nil || err.Error() != needPrefix {
		t.Fatalf("error =\n%v\nwant\n%s", err, needPrefix)
	}
}

func ExampleStrict() {
	type config struct {
		Port int
	}
	_, err := Load[config](Prefix("APP"), Strict(), FromMap(map[string]string{
		"APP_PORT": "8080",
		"APP_POR":  "1",
	}))
	fmt.Println(err)
	// Output:
	// conf: 1 problem
	//   - APP_POR: unknown variable; did you mean APP_PORT?
}

func cloneMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
