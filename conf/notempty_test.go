package conf

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNotEmptyFlagIsAccepted(t *testing.T) {
	t.Parallel()
	type name string
	type config struct {
		URL    string            `conf:"notempty"`
		Req    string            `conf:"required, notempty"`
		Hosts  []string          `conf:"notempty,secret"`
		Labels map[string]string `conf:" notempty "`
		Ptr    *string           `conf:"notempty"`
		Named  name              `conf:"required,notempty,secret"`
		Port   int
	}
	fields, err := Describe[config]()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]Field{}
	for _, f := range fields {
		byPath[f.Path] = f
	}
	if !byPath["URL"].NotEmpty || byPath["URL"].Required || byPath["URL"].Secret {
		t.Fatalf("URL %#v", byPath["URL"])
	}
	if !byPath["Req"].NotEmpty || !byPath["Req"].Required {
		t.Fatalf("Req %#v", byPath["Req"])
	}
	if !byPath["Hosts"].NotEmpty || !byPath["Hosts"].Secret {
		t.Fatalf("Hosts %#v", byPath["Hosts"])
	}
	if !byPath["Labels"].NotEmpty {
		t.Fatalf("Labels %#v", byPath["Labels"])
	}
	if !byPath["Ptr"].NotEmpty || byPath["Ptr"].Type != "string" {
		t.Fatalf("Ptr %#v", byPath["Ptr"])
	}
	if !byPath["Named"].NotEmpty || !byPath["Named"].Required || !byPath["Named"].Secret {
		t.Fatalf("Named %#v", byPath["Named"])
	}
	if byPath["Port"].NotEmpty {
		t.Fatalf("Port %#v", byPath["Port"])
	}

	type list []string
	type ok struct {
		Name string `conf:"notempty"`
		List list   `conf:"notempty"`
	}
	loaded, err := Load[ok](FromMap(map[string]string{
		"NAME": "orders",
		"LIST": "a,b",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Name != "orders" || len(loaded.List) != 2 {
		t.Fatalf("%#v", loaded)
	}
}

func TestNotEmptyFlagRejected(t *testing.T) {
	t.Parallel()
	type config struct {
		N      int             `conf:"notempty"`
		Alias  string          `conf:"nonempty"`
		Spaced string          `conf:"not-empty"`
		When   struct{ N int } `conf:"notempty"`
		Ptr    *int            `conf:"notempty"`
		Deep   **string        `conf:"notempty"`
		Ch     chan int        `conf:"notempty"`
	}
	_, err := Load[config](FromMap(map[string]string{
		"N":     "1",
		"ALIAS": "x",
	}))
	if err == nil {
		t.Fatal("expected tag errors")
	}
	text := err.Error()
	for _, needle := range []string{
		`unknown conf flag "nonempty"`,
		`unknown conf flag "not-empty"`,
		"notempty is only valid on a string, slice, or map",
		"notempty belongs on a value, not on struct",
	} {
		if !strings.Contains(text, needle) {
			t.Errorf("missing %q in\n%s", needle, text)
		}
	}
	// A bad flag on one field does not drop its siblings' tag errors.
	if strings.Count(text, "notempty is only valid") < 4 {
		t.Fatalf("expected one type error per unsuitable field:\n%s", text)
	}

	type mixed struct {
		Name string `conf:"notempty"`
		N    int    `conf:"notempty"`
	}
	cfg, err := Load[mixed](FromMap(map[string]string{"NAME": "ok", "N": "3"}))
	if err == nil || !strings.Contains(err.Error(), "N") {
		t.Fatal(err)
	}
	if cfg.Name != "ok" {
		t.Fatalf("valid field should still load, got %#v", cfg)
	}
}

// wantProblem is one load failure. Value is always empty: an empty-value
// problem must not carry text, and a secret must not be recoverable from it.
type wantProblem struct {
	op     Op
	env    string
	path   string
	secret bool
	msg    string
	value  string
}

func assertLoadProblems(t *testing.T, err error, want ...wantProblem) {
	t.Helper()
	ps := Problems(err)
	if len(ps) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%v", len(ps), len(want), err)
	}
	for i, w := range want {
		p := ps[i]
		if p.Op != w.op || p.Env != w.env || p.Path != w.path || p.Value != w.value || p.Secret != w.secret || p.Msg != w.msg {
			t.Fatalf("problem %d = %#v, want op=%s env=%s path=%s value=%q secret=%v msg=%q", i, p, w.op, w.env, w.path, w.value, w.secret, w.msg)
		}
	}
}

func TestNotEmptyStrings(t *testing.T) {
	t.Parallel()
	type plain struct {
		Name string `conf:"notempty"`
	}
	_, err := Load[plain](FromMap(map[string]string{"NAME": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	cfg, err := Load[plain](FromMap(map[string]string{"NAME": ""}))
	if err == nil || cfg.Name != "" {
		t.Fatalf("empty text should be stored, got %q %v", cfg.Name, err)
	}
	_, err = Load[plain](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	got, err := Load[plain](FromMap(map[string]string{"NAME": " "}))
	if err != nil || got.Name != " " {
		t.Fatalf("whitespace is not empty: %q %v", got.Name, err)
	}
	got, err = Load[plain](FromMap(map[string]string{"NAME": "orders"}))
	if err != nil || got.Name != "orders" {
		t.Fatal(err)
	}

	type label string
	type labeled struct {
		Name label `conf:"notempty"`
	}
	_, err = Load[labeled](FromMap(map[string]string{"NAME": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	ok, err := Load[labeled](FromMap(map[string]string{"NAME": "db"}))
	if err != nil || ok.Name != "db" {
		t.Fatal(err)
	}

	type ptr struct {
		Name *string `conf:"notempty"`
	}
	unset, err := Load[ptr](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	if unset.Name != nil {
		t.Fatal("unset pointer should stay nil")
	}
	empty, err := Load[ptr](FromMap(map[string]string{"NAME": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	if empty.Name == nil || *empty.Name != "" {
		t.Fatalf("empty pointer %#v", empty.Name)
	}
	filled, err := Load[ptr](FromMap(map[string]string{"NAME": "a"}))
	if err != nil || filled.Name == nil || *filled.Name != "a" {
		t.Fatal(err)
	}

	kept := plain{Name: "from-code"}
	if err := LoadInto(&kept, FromMap(nil)); err != nil || kept.Name != "from-code" {
		t.Fatalf("%q %v", kept.Name, err)
	}
	replaced := plain{Name: "from-code"}
	if err := LoadInto(&replaced, FromMap(map[string]string{"NAME": ""})); err == nil || replaced.Name != "" {
		t.Fatalf("env should replace code, got %q %v", replaced.Name, err)
	}

	type nested struct {
		DB struct {
			URL string `conf:"notempty"`
		}
	}
	_, err = Load[nested](FromMap(map[string]string{"DB_URL": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "DB_URL", "DB.URL", false, "value is empty", ""})

	type child struct {
		URL string `conf:"notempty"`
	}
	type parent struct {
		DB *child
	}
	nilChild, err := Load[parent](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "DB_URL", "DB.URL", false, "value is empty", ""})
	if nilChild.DB != nil {
		t.Fatal("nil group should stay nil")
	}
}

func TestNotEmptySlicesAndMaps(t *testing.T) {
	t.Parallel()
	type hosts struct {
		Hosts []string `conf:"notempty"`
	}
	_, err := Load[hosts](FromMap(map[string]string{"HOSTS": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "HOSTS", "Hosts", false, "value is empty", ""})
	stored, err := Load[hosts](FromMap(map[string]string{"HOSTS": ""}))
	if err == nil || stored.Hosts == nil || len(stored.Hosts) != 0 {
		t.Fatalf("empty text decodes to an empty slice, got %#v %v", stored.Hosts, err)
	}
	_, err = Load[hosts](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "HOSTS", "Hosts", false, "value is empty", ""})
	_, err = Load[hosts](FromMap(map[string]string{"HOSTS": "   "}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "HOSTS", "Hosts", false, "value is empty", ""})
	// A slice of one empty element has an element. notempty does not look inside.
	one, err := Load[hosts](FromMap(map[string]string{"HOSTS": ","}))
	if err != nil || len(one.Hosts) != 1 || one.Hosts[0] != "" {
		t.Fatalf("%#v %v", one.Hosts, err)
	}
	many, err := Load[hosts](FromMap(map[string]string{"HOSTS": "a,b"}))
	if err != nil || len(many.Hosts) != 2 {
		t.Fatal(err)
	}
	blank := hosts{Hosts: []string{}}
	if err := LoadInto(&blank, FromMap(nil)); err == nil || len(blank.Hosts) != 0 {
		t.Fatalf("non-nil empty slice is empty: %#v %v", blank.Hosts, err)
	}
	kept := hosts{Hosts: []string{"local"}}
	if err := LoadInto(&kept, FromMap(nil)); err != nil || len(kept.Hosts) != 1 {
		t.Fatal(err)
	}

	type ports struct {
		Ports []int `conf:"notempty"`
	}
	_, err = Load[ports](FromMap(map[string]string{"PORTS": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "PORTS", "Ports", false, "value is empty", ""})
	_, err = Load[ports](FromMap(map[string]string{"PORTS": "nope"}))
	ps := Problems(err)
	if len(ps) != 1 || ps[0].Op != OpParse {
		t.Fatalf("parse failure should not also be reported as empty:\n%v", err)
	}

	type labels struct {
		Labels map[string]string `conf:"notempty"`
	}
	_, err = Load[labels](FromMap(map[string]string{"LABELS": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "LABELS", "Labels", false, "value is empty", ""})
	_, err = Load[labels](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "LABELS", "Labels", false, "value is empty", ""})
	_, err = Load[labels](FromMap(map[string]string{"LABELS": "  "}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "LABELS", "Labels", false, "value is empty", ""})
	entry, err := Load[labels](FromMap(map[string]string{"LABELS": ":"}))
	if err != nil || len(entry.Labels) != 1 {
		t.Fatalf("one entry is not empty: %#v %v", entry.Labels, err)
	}
	got, err := Load[labels](FromMap(map[string]string{"LABELS": "a:b"}))
	if err != nil || got.Labels["a"] != "b" {
		t.Fatal(err)
	}

	type counts struct {
		Counts map[string]int `conf:"notempty"`
	}
	_, err = Load[counts](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "COUNTS", "Counts", false, "value is empty", ""})
	ok, err := Load[counts](FromMap(map[string]string{"COUNTS": "a:1"}))
	if err != nil || ok.Counts["a"] != 1 {
		t.Fatal(err)
	}
}

func TestNotEmptyWithRequiredAndDefault(t *testing.T) {
	t.Parallel()
	type both struct {
		Name string `conf:"required,notempty"`
	}
	// NAME= is present, so required passes and notempty fails.
	_, err := Load[both](FromMap(map[string]string{"NAME": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})
	_, err = Load[both](FromMap(nil))
	assertLoadProblems(t, err,
		wantProblem{OpRequired, "NAME", "Name", false, "required variable is not set", ""},
		wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""},
	)

	type withDefault struct {
		Name string `conf:"notempty" default:"local"`
	}
	got, err := Load[withDefault](FromMap(nil))
	if err != nil || got.Name != "local" {
		t.Fatalf("non-empty default should satisfy notempty, got %q %v", got.Name, err)
	}
	_, err = Load[withDefault](FromMap(map[string]string{"NAME": ""}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""})

	type requiredDefault struct {
		Name string `conf:"required,notempty" default:"local"`
	}
	partial, err := Load[requiredDefault](FromMap(nil))
	assertLoadProblems(t, err, wantProblem{OpRequired, "NAME", "Name", false, "required variable is not set", ""})
	if partial.Name != "local" {
		t.Fatalf("default should still fill, got %q", partial.Name)
	}

	type emptyDefault struct {
		Name  string   `conf:"notempty" default:""`
		Hosts []string `conf:"notempty" default:""`
	}
	_, err = Load[emptyDefault](FromMap(nil))
	assertLoadProblems(t, err,
		wantProblem{OpNotEmpty, "NAME", "Name", false, "value is empty", ""},
		wantProblem{OpNotEmpty, "HOSTS", "Hosts", false, "value is empty", ""},
	)

	type sliceDefault struct {
		Hosts []string `conf:"notempty" default:"a,b"`
	}
	filled, err := Load[sliceDefault](FromMap(nil))
	if err != nil || len(filled.Hosts) != 2 {
		t.Fatalf("%#v %v", filled.Hosts, err)
	}

	var skipped emptyDefault
	if err := ApplyDefaults(&skipped); err != nil {
		t.Fatal(err)
	}
	if skipped.Name != "" || skipped.Hosts == nil {
		t.Fatalf("ApplyDefaults fills defaults and does not enforce notempty: %#v", skipped)
	}
}

func TestNotEmptyCollectedWithOtherProblems(t *testing.T) {
	t.Parallel()
	type config struct {
		URL  string `conf:"required,notempty"`
		Port int    `conf:"required"`
		Wait time.Duration
		Name string `conf:"notempty"`
	}
	_, err := Load[config](Prefix("APP"), Strict(), FromMap(map[string]string{
		"APP_URL":   "",
		"APP_WAIT":  "nope",
		"APP_EXTRA": "1",
	}))
	assertLoadProblems(t, err,
		wantProblem{op: OpParse, env: "APP_WAIT", path: "Wait", msg: `cannot parse "nope" as time.Duration: time: invalid duration "nope"`, value: "nope"},
		wantProblem{OpRequired, "APP_PORT", "Port", false, "required variable is not set", ""},
		wantProblem{OpNotEmpty, "APP_URL", "URL", false, "value is empty", ""},
		wantProblem{OpNotEmpty, "APP_NAME", "Name", false, "value is empty", ""},
		wantProblem{OpUnknown, "APP_EXTRA", "", false, "unknown variable", ""},
	)
}

func TestNotEmptySecretFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const secret = "top-secret-token"
	emptyFile := filepath.Join(dir, "empty")
	secretFile := filepath.Join(dir, "secret")
	spaceFile := filepath.Join(dir, "space")
	listFile := filepath.Join(dir, "list")
	if err := os.WriteFile(emptyFile, []byte("\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(secretFile, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(spaceFile, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(listFile, []byte("a,b\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	type token struct {
		Token string `conf:"secret,notempty"`
	}
	_, err := Load[token](FromMap(map[string]string{"TOKEN_FILE": emptyFile}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "TOKEN", "Token", true, "value is empty", ""})
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("leaked secret: %v", err)
	}

	// The variable wins even when it is empty, so the file is not read.
	_, err = Load[token](FromMap(map[string]string{
		"TOKEN":      "",
		"TOKEN_FILE": secretFile,
	}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "TOKEN", "Token", true, "value is empty", ""})
	if strings.Contains(err.Error(), secret) {
		t.Fatalf("leaked secret: %v", err)
	}

	space, err := Load[token](FromMap(map[string]string{"TOKEN_FILE": spaceFile}))
	if err != nil || space.Token != " " {
		t.Fatalf("trailing newline is removed and a remaining space counts: %q %v", space.Token, err)
	}
	got, err := Load[token](FromMap(map[string]string{"TOKEN_FILE": secretFile}))
	if err != nil || got.Token != secret {
		t.Fatal(err)
	}
	out, err := Explain(got, FromMap(map[string]string{"TOKEN_FILE": secretFile}))
	if err != nil || strings.Contains(out, secret) || !strings.Contains(out, SecretMask) {
		t.Fatalf("explain leaked:\n%s", out)
	}

	type hosts struct {
		Hosts []string `conf:"secret,notempty"`
	}
	_, err = Load[hosts](FromMap(map[string]string{"HOSTS_FILE": emptyFile}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "HOSTS", "Hosts", true, "value is empty", ""})
	listed, err := Load[hosts](FromMap(map[string]string{"HOSTS_FILE": listFile}))
	if err != nil || len(listed.Hosts) != 2 {
		t.Fatalf("%#v %v", listed.Hosts, err)
	}

	type labels struct {
		Labels map[string]string `conf:"secret,notempty"`
	}
	_, err = Load[labels](FromMap(map[string]string{"LABELS_FILE": emptyFile}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "LABELS", "Labels", true, "value is empty", ""})
	_, err = Load[labels](FromMap(map[string]string{"LABELS_FILE": filepath.Join(dir, "missing-map")}))
	ps := Problems(err)
	if len(ps) != 1 || ps[0].Op != OpFile || !ps[0].Secret {
		t.Fatalf("unreadable file is a file error, not an empty value:\n%v", err)
	}
	if strings.Contains(err.Error(), secret) {
		t.Fatal(err)
	}

	_, err = Load[token](FromMap(map[string]string{"TOKEN_FILE": filepath.Join(dir, "missing")}))
	ps = Problems(err)
	if len(ps) != 1 || ps[0].Op != OpFile {
		t.Fatalf("missing file:\n%v", err)
	}
	_, err = Load[token](FromMap(map[string]string{"TOKEN_FILE": "  "}))
	ps = Problems(err)
	if len(ps) != 1 || ps[0].Op != OpFile || !strings.Contains(ps[0].Msg, "TOKEN_FILE is empty") {
		t.Fatalf("blank file path:\n%v", err)
	}

	type plain struct {
		Token string `conf:"notempty"`
	}
	plainCfg, err := Load[plain](FromMap(map[string]string{"TOKEN_FILE": secretFile}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "TOKEN", "Token", false, "value is empty", ""})
	if plainCfg.Token != "" || strings.Contains(err.Error(), secret) {
		t.Fatalf("non-secret read the file: %q %v", plainCfg.Token, err)
	}

	type required struct {
		Token string `conf:"required,secret,notempty"`
	}
	_, err = Load[required](FromMap(map[string]string{"TOKEN_FILE": emptyFile}))
	assertLoadProblems(t, err, wantProblem{OpNotEmpty, "TOKEN", "Token", true, "value is empty", ""})
	_, err = Load[required](FromMap(nil))
	assertLoadProblems(t, err,
		wantProblem{OpRequired, "TOKEN", "Token", false, "required variable is not set", ""},
		wantProblem{OpNotEmpty, "TOKEN", "Token", true, "value is empty", ""},
	)
}

func TestNotEmptyInMarkdownAndDotEnv(t *testing.T) {
	t.Parallel()
	type config struct {
		URL   string   `conf:"required,notempty" desc:"Database URL"`
		Hosts []string `conf:"notempty,secret" desc:"Broker list"`
		Name  string   `default:"local"`
	}
	md, err := Markdown[config](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	wantMD := strings.Join([]string{
		"| Variable | Type | Required | Not empty | Secret | Default | Description |",
		"| --- | --- | --- | --- | --- | --- | --- |",
		"| `APP_URL` | `string` | yes | yes |  |  | Database URL |",
		"| `APP_HOSTS` or `APP_HOSTS_FILE` | `list of string separated by \",\"` |  | yes | yes |  | Broker list |",
		"| `APP_NAME` | `string` |  |  |  | `local` |  |",
		"",
		"A secret may be set with the variable or with the variable plus `_FILE`, a path to a file. Trailing newlines are removed. When both are set, the variable wins, even if it is empty.",
		"",
	}, "\n")
	if md != wantMD {
		t.Fatalf("markdown =\n%s\nwant\n%s", md, wantMD)
	}
	env, err := DotEnv[config](Prefix("APP"))
	if err != nil {
		t.Fatal(err)
	}
	wantEnv := strings.Join([]string{
		"# Database URL",
		"# type: string required notempty",
		"APP_URL=",
		"",
		"# Broker list",
		"# type: list of string separated by \",\" notempty secret",
		"# APP_HOSTS_FILE is a path to a file. Trailing newlines are removed. APP_HOSTS wins when both are set, even if APP_HOSTS is empty.",
		"# APP_HOSTS=",
		"# APP_HOSTS_FILE=",
		"",
		"# type: string",
		"APP_NAME=local",
		"",
	}, "\n")
	if env != wantEnv {
		t.Fatalf("dotenv =\n%s\nwant\n%s", env, wantEnv)
	}
}
