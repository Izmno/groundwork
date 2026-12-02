package conf

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestRequiredErrorNamesEveryVariable checks that a missing required variable
// is reported by its environment name and its Go path, including prefixes,
// renamed segments, absolute names, nested fields, and secrets.
func TestRequiredErrorNamesEveryVariable(t *testing.T) {
	t.Parallel()
	type db struct {
		URL string `conf:"required" desc:"database url"`
	}
	type config struct {
		Port   int    `conf:"required"`
		Host   string `env:"ADDR" conf:"required"`
		DB     db
		Region string `env:"/AWS_REGION" conf:"required"`
		Token  string `conf:"required,secret"`
	}
	_, err := Load[config](Prefix("my-app"), FromMap(nil))
	want := strings.Join([]string{
		"conf: 5 problems",
		"  - MY_APP_PORT (Port): required variable is not set",
		"  - MY_APP_ADDR (Host): required variable is not set",
		"  - MY_APP_DB_URL (DB.URL): required variable is not set",
		"  - AWS_REGION (Region): required variable is not set",
		"  - MY_APP_TOKEN (Token): required variable is not set",
	}, "\n")
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	wrapped := fmt.Errorf("startup: %w", err)
	ps := Problems(wrapped)
	if len(ps) != 5 {
		t.Fatalf("wrapped problems = %#v", ps)
	}
	for _, p := range ps {
		if p.Op != OpRequired || p.Value != "" || p.Secret || p.Err != nil {
			t.Fatalf("problem = %#v", p)
		}
		if p.Env == "" || !strings.Contains(p.Error(), p.Env) {
			t.Fatalf("problem does not name its variable: %#v", p)
		}
	}
}

func TestRequiredNamesOnlyTheMissingVariable(t *testing.T) {
	t.Parallel()
	type config struct {
		Host string `conf:"required"`
		Port int    `conf:"required"`
	}
	cases := []struct {
		name string
		env  map[string]string
		want string
	}{
		{
			name: "both",
			want: strings.Join([]string{
				"conf: 2 problems",
				"  - HOST (Host): required variable is not set",
				"  - PORT (Port): required variable is not set",
			}, "\n"),
		},
		{
			name: "empty host is present",
			env:  map[string]string{"HOST": ""},
			want: "conf: 1 problem\n  - PORT (Port): required variable is not set",
		},
		{
			name: "zero port is present",
			env:  map[string]string{"PORT": "0"},
			want: "conf: 1 problem\n  - HOST (Host): required variable is not set",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := Load[config](FromMap(tc.env))
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error =\n%v\nwant\n%s", err, tc.want)
			}
		})
	}
}

func TestRequiredAcceptsPresentZeros(t *testing.T) {
	t.Parallel()
	type config struct {
		Name    string  `conf:"required"`
		Enabled bool    `conf:"required"`
		N       int     `conf:"required"`
		Note    *string `conf:"required"`
	}
	cfg, err := Load[config](FromMap(map[string]string{
		"NAME":    "",
		"ENABLED": "false",
		"N":       "0",
		"NOTE":    "",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "" || cfg.Enabled || cfg.N != 0 || cfg.Note == nil || *cfg.Note != "" {
		t.Fatalf("%#v", cfg)
	}
}

func TestRequiredIgnoresDefault(t *testing.T) {
	t.Parallel()
	type config struct {
		Port int `conf:"required" default:"8080"`
	}
	cfg, err := Load[config](FromMap(nil))
	const want = "conf: 1 problem\n  - PORT (Port): required variable is not set"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
	if strings.Contains(err.Error(), "8080") {
		t.Fatalf("default leaked into the error: %v", err)
	}
	if cfg.Port != 8080 {
		t.Fatalf("port = %d, want the default kept on the partial value", cfg.Port)
	}
}

func TestRequiredInNilPointerIsNamed(t *testing.T) {
	t.Parallel()
	type config struct {
		DB *struct {
			URL string `conf:"required"`
		}
	}
	_, err := Load[config](FromMap(nil))
	const want = "conf: 1 problem\n  - DB_URL (DB.URL): required variable is not set"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

func TestRequiredInlineName(t *testing.T) {
	t.Parallel()
	type server struct {
		Addr string `conf:"required"`
	}
	type config struct {
		Server server `env:",inline"`
	}
	_, err := Load[config](FromMap(nil))
	const want = "conf: 1 problem\n  - ADDR (Server.Addr): required variable is not set"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

func TestRequiredSecretFileCountsAsSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	type config struct {
		Token string `conf:"required,secret"`
	}
	cfg, err := Load[config](Prefix("APP"), FromMap(map[string]string{
		"APP_TOKEN_FILE": path,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "from-file" {
		t.Fatalf("token = %q", cfg.Token)
	}

	_, err = Load[config](Prefix("APP"), FromMap(nil))
	const want = "conf: 1 problem\n  - APP_TOKEN (Token): required variable is not set"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

// checkedDB is the regression fixture for a required field under a nil pointer.
// Validate reports once the pointer exists, which is how a skipped nil group
// is distinguished from a group Load had to allocate.
type checkedDB struct {
	URL string `conf:"required"`
}

func (d checkedDB) Validate() error {
	if d.URL == "" {
		return errors.New("inner checked")
	}
	return nil
}

// TestRequiredAllocatesNilStructPointer locks the documented rule that a nil
// struct pointer is allocated when a field inside it is required, even when
// that variable is missing and nothing else in the subtree was set.
func TestRequiredAllocatesNilStructPointer(t *testing.T) {
	t.Parallel()

	t.Run("missing", func(t *testing.T) {
		t.Parallel()
		type config struct {
			DB *checkedDB
		}
		cfg, err := Load[config](FromMap(nil))
		want := strings.Join([]string{
			"conf: 2 problems",
			"  - DB_URL (DB.URL): required variable is not set",
			"  - DB (DB): inner checked",
		}, "\n")
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
		if cfg.DB == nil {
			t.Fatal("required field did not allocate the parent pointer")
		}
		if cfg.DB.URL != "" {
			t.Fatalf("url = %q", cfg.DB.URL)
		}
	})

	t.Run("nested", func(t *testing.T) {
		t.Parallel()
		type config struct {
			Outer *struct {
				Inner *struct {
					URL string `conf:"required"`
				}
			}
		}
		cfg, err := Load[config](FromMap(nil))
		const want = "conf: 1 problem\n  - OUTER_INNER_URL (Outer.Inner.URL): required variable is not set"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
		if cfg.Outer == nil || cfg.Outer.Inner == nil {
			t.Fatalf("pointers = %#v", cfg.Outer)
		}
	})

	t.Run("present value", func(t *testing.T) {
		t.Parallel()
		type config struct {
			DB *checkedDB
		}
		cfg, err := Load[config](FromMap(map[string]string{"DB_URL": "postgres://db"}))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DB == nil || cfg.DB.URL != "postgres://db" {
			t.Fatalf("%#v", cfg.DB)
		}
	})

	t.Run("optional stays nil", func(t *testing.T) {
		t.Parallel()
		type config struct {
			DB *struct {
				URL string
			}
		}
		cfg, err := Load[config](FromMap(nil))
		if err != nil {
			t.Fatal(err)
		}
		if cfg.DB != nil {
			t.Fatal("optional group should stay nil")
		}
	})
}

func TestMustLoadNamesTheMissingVariable(t *testing.T) {
	t.Parallel()
	type config struct {
		Port int `conf:"required"`
	}
	defer func() {
		r := recover()
		err, ok := r.(error)
		const want = "conf: 1 problem\n  - PORT (Port): required variable is not set"
		if !ok || err.Error() != want {
			t.Fatalf("panic = %#v", r)
		}
	}()
	MustLoad[config](FromMap(nil))
}
