package conf

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const emptyEnvMsg = `empty env tag; remove it, or use env:",inline" to flatten`

func TestEnvTag_EmptyOnNamedStruct(t *testing.T) {
	t.Parallel()
	type db struct {
		Host string
	}
	type cfg struct {
		DB db `env:""`
	}
	_, err := Describe[cfg]()
	requireEmptyEnv(t, err, "DB")
}

func TestEnvTag_WhitespaceOnly(t *testing.T) {
	t.Parallel()
	type db struct {
		Host string
	}
	type cfg struct {
		DB db `env:"   "`
	}
	_, err := Describe[cfg]()
	requireEmptyEnv(t, err, "DB")
}

func TestEnvTag_EmptyOnLeaf(t *testing.T) {
	t.Parallel()
	type cfg struct {
		X string `env:""`
	}
	_, err := Describe[cfg]()
	requireEmptyEnv(t, err, "X")
	if strings.Contains(err.Error(), "env inline requires a nested struct") {
		t.Fatalf("error text still says inline: %v", err)
	}
}

func TestEnvTag_EmptyOnEmbeddedAndNested(t *testing.T) {
	t.Parallel()
	t.Run("embedded", func(t *testing.T) {
		t.Parallel()
		type base struct {
			Host string `conf:"required"`
		}
		type cfg struct {
			base `env:""`
			Port int
		}
		_, err := Load[cfg](FromMap(nil))
		requireEmptyEnv(t, err, "base")
	})
	t.Run("nested", func(t *testing.T) {
		t.Parallel()
		type db struct {
			Host string `conf:"required"`
		}
		type mid struct {
			DB db `env:""`
		}
		type cfg struct {
			Outer mid
			Name  string
		}
		_, err := Load[cfg](FromMap(nil))
		requireEmptyEnv(t, err, "Outer.DB")
	})
}

func TestEnvTag_EmptyReportedEverywhere(t *testing.T) {
	t.Parallel()
	type db struct {
		Host string
	}
	type cfg struct {
		DB db `env:""`
	}
	checks := []struct {
		name string
		fn   func() error
	}{
		{"Load", func() error {
			_, err := Load[cfg](FromMap(nil))
			return err
		}},
		{"LoadInto", func() error {
			var c cfg
			return LoadInto(&c, FromMap(nil))
		}},
		{"ApplyDefaults", func() error {
			var c cfg
			return ApplyDefaults(&c)
		}},
		{"Describe", func() error {
			_, err := Describe[cfg]()
			return err
		}},
		{"Markdown", func() error {
			_, err := Markdown[cfg]()
			return err
		}},
		{"DotEnv", func() error {
			_, err := DotEnv[cfg]()
			return err
		}},
		{"Inspect", func() error {
			_, err := Inspect(cfg{})
			return err
		}},
		{"Explain", func() error {
			_, err := Explain(cfg{})
			return err
		}},
	}
	for _, tc := range checks {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			err := tc.fn()
			var e *Error
			if !errors.As(err, &e) {
				t.Fatalf("errors.As: %v", err)
			}
			requireEmptyEnv(t, err, "DB")
		})
	}
	t.Run("MustLoad", func(t *testing.T) {
		t.Parallel()
		defer func() {
			r := recover()
			e, ok := r.(*Error)
			if !ok {
				t.Fatalf("panic value = %#v", r)
			}
			var as *Error
			if !errors.As(e, &as) {
				t.Fatalf("errors.As: %v", e)
			}
			requireEmptyEnv(t, e, "DB")
		}()
		MustLoad[cfg](FromMap(nil))
	})
}

func TestEnvTag_EmptyCollected(t *testing.T) {
	t.Parallel()
	type db struct {
		Host string
	}
	type cfg struct {
		DB   db  `env:""`
		Port int `conf:"required"`
	}
	_, err := Load[cfg](FromMap(nil))
	var e *Error
	if !errors.As(err, &e) || e == nil {
		t.Fatalf("got %T %v", err, err)
	}
	if len(e.Problems) != 2 {
		t.Fatalf("got %d problems:\n%v", len(e.Problems), err)
	}
	var tag, required bool
	for _, p := range e.Problems {
		switch p.Op {
		case OpTag:
			if p.Env != "" || p.Path != "DB" || p.Msg != emptyEnvMsg {
				t.Fatalf("tag problem = %+v", p)
			}
			tag = true
		case OpRequired:
			if p.Env != "PORT" {
				t.Fatalf("required problem = %+v", p)
			}
			required = true
		default:
			t.Fatalf("unexpected problem = %+v", p)
		}
	}
	if !tag || !required {
		t.Fatalf("problems = %+v", e.Problems)
	}
}

func TestEnvTag_DocumentedFormsUnchanged(t *testing.T) {
	t.Parallel()
	type host struct {
		Host string
	}
	type port struct {
		Port int
	}
	type inner struct {
		Absent string
		Named  string `env:"NAME"`
		Abs    string `env:"/ABS"`
		Skip   string `env:"-"`
	}
	type cfg struct {
		HTTP   inner
		Flat   host `env:",inline"`
		Spaced port `env:" ,inline"`
	}
	fields, err := Describe[cfg](Prefix("app"))
	if err != nil {
		t.Fatal(err)
	}
	got := make([]string, len(fields))
	for i, f := range fields {
		got[i] = f.Env
	}
	// Names this struct produces with Prefix("app"): absent, NAME, absolute,
	// skip, ",inline", and a blank name before the inline comma.
	want := []string{
		"APP_HTTP_ABSENT",
		"APP_HTTP_NAME",
		"ABS",
		"APP_HOST",
		"APP_PORT",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("Env =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	malformed := []struct {
		name string
		fn   func() error
		msg  string
	}{
		{
			name: "absolute with option",
			fn: func() error {
				type bad struct {
					X string `env:"/X,inline"`
				}
				_, err := Describe[bad]()
				return err
			},
			msg: `absolute env name "/X,inline" cannot include options`,
		},
		{
			name: "name with inline",
			fn: func() error {
				type bad struct {
					X string `env:"X,inline"`
				}
				_, err := Describe[bad]()
				return err
			},
			msg: `env option inline cannot be combined with a name`,
		},
		{
			name: "unknown option",
			fn: func() error {
				type bad struct {
					X string `env:",other"`
				}
				_, err := Describe[bad]()
				return err
			},
			msg: `unknown env option "other"`,
		},
	}
	for _, tc := range malformed {
		err := tc.fn()
		ps := Problems(err)
		if len(ps) != 1 || ps[0].Op != OpTag || ps[0].Msg != tc.msg {
			t.Errorf("%s: got %v, want one tag problem %q", tc.name, err, tc.msg)
		}
	}
}

func TestEnvTag_Docs(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	list := exec.Command("go", "list", "-m")
	list.Dir = root
	mod, err := list.Output()
	if err != nil {
		t.Fatalf("go list -m: %v", err)
	}
	cmd := exec.Command("go", "doc", strings.TrimSpace(string(mod))+"/conf")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go doc: %v\n%s", err, out)
	}
	const sentence = "Any other env value, including an empty one, is a tag problem."
	doc := string(out)
	if !strings.Contains(doc, sentence) {
		t.Fatalf("package doc missing %q\n%s", sentence, doc)
	}
	if strings.Contains(doc, `env:""`) {
		t.Fatal(`go doc output contains env:""`)
	}
	readme, err := os.ReadFile(filepath.Join(root, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	text := string(readme)
	if strings.Contains(text, `env:""`) {
		t.Fatal(`README contains env:""`)
	}
	if !strings.Contains(text, "closed list") {
		t.Fatal("README tag section does not say the env list is closed")
	}
	if !strings.Contains(text, sentence) {
		t.Fatal("README does not reject an empty env value")
	}
}

func requireEmptyEnv(t *testing.T, err error, path string) {
	t.Helper()
	if err == nil {
		t.Fatal("expected a tag problem")
	}
	ps := Problems(err)
	if len(ps) != 1 {
		t.Fatalf("got %d problems:\n%v", len(ps), err)
	}
	p := ps[0]
	if p.Op != OpTag || p.Env != "" || p.Path != path || p.Msg != emptyEnvMsg {
		t.Fatalf("problem = %+v", p)
	}
	want := "conf: 1 problem\n  - " + path + ": " + emptyEnvMsg
	if err.Error() != want {
		t.Fatalf("error =\n%s\nwant\n%s", err, want)
	}
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			t.Fatal("go.mod not found")
		}
		dir = parent
	}
}
