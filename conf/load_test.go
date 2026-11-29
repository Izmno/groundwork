package conf_test

import (
	"encoding"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"log/slog"

	"github.com/Izmno/groundwork/conf"
)

func TestNames(t *testing.T) {
	t.Parallel()
	type config struct {
		HTTPServer struct {
			ReadHeaderTimeout int
		}
		DBURL  string
		UserID string
		IDs    []string
		APIKey string
	}
	fields, err := conf.Describe[config](conf.Prefix("orders"))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, f := range fields {
		got[f.Path] = f.Env
	}
	want := map[string]string{
		"HTTPServer.ReadHeaderTimeout": "ORDERS_HTTP_SERVER_READ_HEADER_TIMEOUT",
		"DBURL":                        "ORDERS_DB_URL",
		"UserID":                       "ORDERS_USER_ID",
		"IDs":                          "ORDERS_IDS",
		"APIKey":                       "ORDERS_API_KEY",
	}
	for path, env := range want {
		if got[path] != env {
			t.Errorf("path %s env = %q, want %q", path, got[path], env)
		}
	}
	if len(got) != len(want) {
		t.Fatalf("fields = %#v", got)
	}
}

func TestTagsAndPrefix(t *testing.T) {
	t.Parallel()
	type server struct {
		Addr string `env:"ADDRESS" desc:"bind address"`
	}
	type config struct {
		Server     server
		Flat       server `env:",inline"`
		Region     string `env:"/AWS_REGION"`
		Skipped    string `env:"-"`
		ListenAddr string `env:"listen-addr"`
	}
	fields, err := conf.Describe[config](conf.Prefix("my-app"))
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string]conf.Field{}
	for _, f := range fields {
		byPath[f.Path] = f
	}
	if _, ok := byPath["Skipped"]; ok {
		t.Fatal("skipped field was described")
	}
	checks := []struct {
		path string
		env  string
	}{
		{"Server.Addr", "MY_APP_SERVER_ADDRESS"},
		{"Flat.Addr", "MY_APP_ADDRESS"},
		{"Region", "AWS_REGION"},
		{"ListenAddr", "MY_APP_LISTEN_ADDR"},
	}
	for _, c := range checks {
		f, ok := byPath[c.path]
		if !ok {
			t.Errorf("missing path %s in %#v", c.path, byPath)
			continue
		}
		if f.Env != c.env {
			t.Errorf("%s env = %q, want %q", c.path, f.Env, c.env)
		}
	}
	if byPath["Server.Addr"].Description != "bind address" {
		t.Fatalf("description = %q", byPath["Server.Addr"].Description)
	}
}

func TestAnonymousEmbeddedIsPromoted(t *testing.T) {
	t.Parallel()
	type base struct {
		Zone string
	}
	type config struct {
		base
		Port int
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{
		"ZONE": "eu",
		"PORT": "7",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Zone != "eu" || cfg.Port != 7 {
		t.Fatalf("%#v", cfg)
	}
	fields, err := conf.Describe[config]()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range fields {
		if f.Path == "base.Zone" {
			t.Fatal("embedded type name leaked into the path")
		}
	}
}

type hidden struct {
	Port int
}

func TestUnexportedEmbeddedPromotion(t *testing.T) {
	t.Parallel()
	type config struct {
		hidden
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{"PORT": "9"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 9 {
		t.Fatalf("promoted port = %d", cfg.Port)
	}
}

func TestUnexportedFieldIsIgnored(t *testing.T) {
	t.Parallel()
	type config struct {
		port int `env:"PORT" conf:"required"`
		Host string
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{
		"PORT": "1",
		"HOST": "web",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Host != "web" || cfg.port != 0 {
		t.Fatalf("%#v", cfg)
	}
}

func TestDefaultsDoNotClobberCode(t *testing.T) {
	t.Parallel()
	type inner struct {
		Host string `default:"localhost"`
		Port int    `default:"5432"`
	}
	type config struct {
		Name  string `default:"app"`
		Inner inner
	}
	cfg := config{Name: "custom", Inner: inner{Port: 1}}
	if err := conf.ApplyDefaults(&cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "custom" || cfg.Inner.Port != 1 || cfg.Inner.Host != "localhost" {
		t.Fatalf("after defaults %#v", cfg)
	}
	err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{
		"NAME":       "from-env",
		"INNER_PORT": "9",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "from-env" || cfg.Inner.Port != 9 || cfg.Inner.Host != "localhost" {
		t.Fatalf("after load %#v", cfg)
	}
}

func TestRequiredMeansPresent(t *testing.T) {
	t.Parallel()
	type config struct {
		Name    string `conf:"required"`
		Enabled bool   `conf:"required"`
		N       int    `conf:"required"`
		Port    int    `default:"80" conf:"required"`
	}
	_, err := conf.Load[config](conf.FromMap(map[string]string{}))
	if err == nil {
		t.Fatal("expected required errors")
	}
	var ce *conf.Error
	if !errors.As(err, &ce) {
		t.Fatalf("%T %v", err, err)
	}
	if len(ce.Problems) != 4 {
		t.Fatalf("problems = %#v", ce.Problems)
	}
	for _, p := range ce.Problems {
		if p.Op != conf.OpRequired {
			t.Fatalf("op %s", p.Op)
		}
	}

	cfg, err := conf.Load[config](conf.FromMap(map[string]string{
		"NAME":    "",
		"ENABLED": "false",
		"N":       "0",
		"PORT":    "0",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Name != "" || cfg.Enabled || cfg.N != 0 || cfg.Port != 0 {
		t.Fatalf("%#v", cfg)
	}

	partial, err := conf.Load[config](conf.FromMap(nil))
	if err == nil {
		t.Fatal("expected error")
	}
	if partial.Port != 80 {
		t.Fatalf("default should still fill a required field, got %d", partial.Port)
	}
}

func TestCollectsEveryProblem(t *testing.T) {
	t.Parallel()
	_, err := conf.Load[validating](conf.FromMap(map[string]string{
		"PORT": "nope",
		"HOST": "bad",
	}))
	if err == nil {
		t.Fatal("expected problems")
	}
	text := err.Error()
	for _, needle := range []string{"PORT", "cannot parse", "NAME", "required", "bad host"} {
		if !strings.Contains(text, needle) {
			t.Errorf("error %q missing %q", text, needle)
		}
	}
	if len(conf.Problems(err)) != 3 {
		t.Fatalf("%v", err)
	}
}

type validating struct {
	Port int
	Name string `conf:"required"`
	Host string
}

func (v validating) Validate() error {
	if v.Host == "bad" {
		return errors.New("bad host")
	}
	return nil
}

func TestNestedPointerReceiverValidate(t *testing.T) {
	t.Parallel()
	type config struct {
		DB dbConfig
	}
	_, err := conf.Load[config](conf.FromMap(map[string]string{"DB_NAME": "x"}))
	if err == nil || !strings.Contains(err.Error(), "db name too short") {
		t.Fatal(err)
	}
}

type dbConfig struct {
	Name string
}

func (d *dbConfig) Validate() error {
	if len(d.Name) < 3 {
		return errors.New("db name too short")
	}
	return nil
}

func TestValidateCanReturnConfError(t *testing.T) {
	t.Parallel()
	_, err := conf.Load[multi](conf.FromMap(map[string]string{}))
	ps := conf.Problems(err)
	if len(ps) != 2 || ps[0].Env != "A" || ps[1].Env != "B" {
		t.Fatalf("%#v", ps)
	}
}

type multi struct {
	A string
	B string
}

func (m multi) Validate() error {
	return &conf.Error{Problems: []conf.Problem{
		{Op: conf.OpValidate, Env: "A", Path: "A", Msg: "missing a"},
		{Op: conf.OpValidate, Env: "B", Path: "B", Msg: "missing b"},
	}}
}

func TestSecretMaskAndFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "token")
	if err := os.WriteFile(path, []byte("super-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	type config struct {
		Token string `conf:"secret,required"`
		N     int    `conf:"secret"`
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{
		"TOKEN_FILE": path,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "super-secret" {
		t.Fatalf("token = %q", cfg.Token)
	}
	out, err := conf.Explain(cfg, conf.FromMap(map[string]string{"TOKEN_FILE": path}))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "super-secret") || !strings.Contains(out, conf.SecretMask) || !strings.Contains(out, "[file]") {
		t.Fatalf("explain leaked or lost the mask:\n%s", out)
	}

	_, err = conf.Load[config](conf.FromMap(map[string]string{"N": "nope-secret"}))
	if err == nil || strings.Contains(err.Error(), "nope-secret") {
		t.Fatalf("secret leaked: %v", err)
	}

	direct := filepath.Join(dir, "other")
	if err := os.WriteFile(direct, []byte("from-file\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err = conf.Load[config](conf.FromMap(map[string]string{
		"TOKEN":      "from-env",
		"TOKEN_FILE": direct,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Token != "from-env" {
		t.Fatalf("env should win, got %q", cfg.Token)
	}

	_, err = conf.Load[config](conf.FromMap(map[string]string{
		"TOKEN_FILE": filepath.Join(dir, "missing"),
	}))
	if err == nil || !strings.Contains(err.Error(), "TOKEN_FILE") {
		t.Fatal(err)
	}

	type plain struct {
		Token string
	}
	plainCfg, err := conf.Load[plain](conf.FromMap(map[string]string{
		"TOKEN_FILE": path,
	}))
	if err != nil {
		t.Fatal(err)
	}
	if plainCfg.Token != "" {
		t.Fatal("non-secret field read _FILE")
	}
}

func TestTypes(t *testing.T) {
	t.Parallel()
	type label string
	type port int
	type config struct {
		S     string
		Label label
		B     bool
		I     int
		I8    int8
		U     uint
		U16   uint16
		F     float64
		F32   float32
		D     time.Duration
		T     time.Time
		URL   url.URL
		UPtr  *url.URL
		Level slog.Level
		SS    []string
		IS    []int `sep:";"`
		M     map[string]int
		MI    map[int]string `kv:"="`
		P     *int
		PS    *string
		Port  port
		Text  texty
		Color color
	}
	when := "2024-05-06T07:08:09.5Z"
	env := map[string]string{
		"S":     "hello",
		"LABEL": "west",
		"B":     "true",
		"I":     "-3",
		"I8":    "12",
		"U":     "4",
		"U16":   "6",
		"F":     "1.5",
		"F32":   "2.25",
		"D":     "1500ms",
		"T":     when,
		"URL":   "https://example.com/x",
		"U_PTR": "https://example.com/y",
		"LEVEL": "debug",
		"SS":    "a, b,",
		"IS":    "1; 2",
		"M":     "a:1,b:2",
		"MI":    "3=three,4=four",
		"P":     "0",
		"PS":    "",
		"PORT":  "443",
		"TEXT":  "7",
		"COLOR": "blue",
	}
	cfg, err := conf.Load[config](conf.FromMap(env), conf.WithDecoder[color](func(s string) (color, error) {
		if s != "blue" {
			return "", errors.New("only blue")
		}
		return color(s), nil
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.S != "hello" || cfg.Label != "west" || !cfg.B || cfg.I != -3 || cfg.I8 != 12 {
		t.Fatalf("basics %#v", cfg)
	}
	if cfg.U != 4 || cfg.U16 != 6 || cfg.F != 1.5 || cfg.F32 != 2.25 {
		t.Fatalf("numbers %#v", cfg)
	}
	if cfg.D != 1500*time.Millisecond {
		t.Fatalf("duration %s", cfg.D)
	}
	gotTime := cfg.T.Format(time.RFC3339Nano)
	if gotTime != "2024-05-06T07:08:09.5Z" {
		t.Fatalf("time %s", gotTime)
	}
	if cfg.URL.String() != "https://example.com/x" || cfg.UPtr == nil || cfg.UPtr.Host != "example.com" {
		t.Fatalf("urls %#v %v", cfg.URL, cfg.UPtr)
	}
	if cfg.Level != slog.LevelDebug {
		t.Fatalf("level %v", cfg.Level)
	}
	if len(cfg.SS) != 2 || cfg.SS[0] != "a" || cfg.SS[1] != "b" {
		t.Fatalf("slice %#v", cfg.SS)
	}
	if len(cfg.IS) != 2 || cfg.IS[0] != 1 || cfg.IS[1] != 2 {
		t.Fatalf("sep slice %#v", cfg.IS)
	}
	if cfg.M["a"] != 1 || cfg.M["b"] != 2 || cfg.MI[3] != "three" {
		t.Fatalf("maps %#v %#v", cfg.M, cfg.MI)
	}
	if cfg.P == nil || *cfg.P != 0 || cfg.PS == nil || *cfg.PS != "" {
		t.Fatalf("pointers %#v %#v", cfg.P, cfg.PS)
	}
	if cfg.Port != 443 || cfg.Text.N != 7 || cfg.Color != "blue" {
		t.Fatalf("custom %#v", cfg)
	}

	unset, err := conf.Load[config](conf.FromMap(map[string]string{}))
	if err != nil {
		t.Fatal(err)
	}
	if unset.P != nil || unset.PS != nil || unset.UPtr != nil {
		t.Fatal("unset pointers should stay nil")
	}
}

type texty struct{ N int }

func (t *texty) UnmarshalText(b []byte) error {
	n, err := strconv.Atoi(string(b))
	if err != nil {
		return err
	}
	t.N = n
	return nil
}

type color string

func TestLevelAndTimeEdges(t *testing.T) {
	t.Parallel()
	type config struct {
		Level slog.Level
		When  time.Time
	}
	cfg, err := conf.Load[config](conf.FromMap(map[string]string{
		"LEVEL": "-4",
		"WHEN":  "2020-01-02T03:04:05Z",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Level != slog.LevelDebug {
		t.Fatalf("level %v", cfg.Level)
	}
	if cfg.When.UTC().Format(time.RFC3339) != "2020-01-02T03:04:05Z" {
		t.Fatalf("when %s", cfg.When)
	}
	_, err = conf.Load[config](conf.FromMap(map[string]string{"LEVEL": "nope"}))
	if err == nil {
		t.Fatal("expected bad level")
	}
}

func TestOverflowAndUnsupported(t *testing.T) {
	t.Parallel()
	type config struct {
		N int8
		C chan int
	}
	_, err := conf.Load[config](conf.FromMap(map[string]string{"N": "200", "C": "x"}))
	if err == nil {
		t.Fatal("expected errors")
	}
	text := err.Error()
	if !strings.Contains(text, "N") || !strings.Contains(text, "C") || !strings.Contains(text, "unsupported") {
		t.Fatal(text)
	}
	var numErr *strconv.NumError
	if !errors.As(err, &numErr) {
		t.Fatal("parse error should unwrap to strconv")
	}
}

func TestNilStructPointerStaysNilUntilNeeded(t *testing.T) {
	t.Parallel()
	type child struct {
		URL string
	}
	type config struct {
		DB *child
	}
	cfg, err := conf.Load[config](conf.FromMap(nil))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB != nil {
		t.Fatal("optional group should stay nil")
	}
	cfg, err = conf.Load[config](conf.FromMap(map[string]string{"DB_URL": "postgres://db"}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DB == nil || cfg.DB.URL != "postgres://db" {
		t.Fatalf("%#v", cfg.DB)
	}

	type withDefault struct {
		DB *struct {
			URL string `default:"local"`
		}
	}
	def, err := conf.Load[withDefault](conf.FromMap(nil))
	if err != nil {
		t.Fatal(err)
	}
	if def.DB == nil || def.DB.URL != "local" {
		t.Fatalf("%#v", def.DB)
	}
}

func TestStrict(t *testing.T) {
	t.Parallel()
	type config struct {
		Port  int
		Token string `conf:"secret"`
	}
	_, err := conf.Load[config](conf.Prefix("ORDERS"), conf.Strict(), conf.FromMap(map[string]string{
		"ORDERS_PORT":       "1",
		"ORDERS_PRT":        "2",
		"ORDERS_TOKEN":      "present",
		"ORDERS_TOKEN_FILE": "/run/secret",
		"OTHER":             "ignored",
	}))
	if err == nil || !strings.Contains(err.Error(), "ORDERS_PRT") || !strings.Contains(err.Error(), "ORDERS_PORT") {
		t.Fatal(err)
	}
	if strings.Contains(err.Error(), "OTHER") || strings.Contains(err.Error(), "ORDERS_TOKEN_FILE") {
		t.Fatalf("strict flagged a known or unrelated key: %v", err)
	}

	_, err = conf.Load[config](conf.Strict(), conf.FromMap(map[string]string{"NOPE": "1"}))
	if err == nil || !strings.Contains(err.Error(), "NOPE") {
		t.Fatal(err)
	}
	_, err = conf.Load[config](conf.Strict(), conf.FromLookup(func(string) (string, bool) { return "", false }))
	if err == nil || !strings.Contains(err.Error(), "FromMap") {
		t.Fatal(err)
	}
}

func TestDuplicateAndBadTags(t *testing.T) {
	t.Parallel()
	type a struct{ Port int }
	type b struct{ Port int }
	type config struct {
		a
		b
		X string `conf:"nope"`
		Y int    `sep:","`
		Z struct {
			N int
		} `conf:"required"`
		W string `env:",inline"`
	}
	_, err := conf.Load[config](conf.FromMap(nil))
	if err == nil {
		t.Fatal("expected tag errors")
	}
	text := err.Error()
	for _, needle := range []string{"duplicate", "nope", "sep", "required and secret", "inline"} {
		if !strings.Contains(text, needle) {
			t.Errorf("missing %q in %s", needle, text)
		}
	}
}

func TestBadPrefixAndDestination(t *testing.T) {
	t.Parallel()
	type config struct{ N int }
	if _, err := conf.Load[config](conf.Prefix("nope!")); err == nil {
		t.Fatal("expected bad prefix")
	}
	if _, err := conf.Load[*config](); err == nil {
		t.Fatal("pointer type should be rejected")
	}
	if err := conf.LoadInto(config{}, conf.FromMap(nil)); err == nil {
		t.Fatal("non-pointer should be rejected")
	}
	if err := conf.ApplyDefaults(nil); err == nil {
		t.Fatal("nil destination")
	}
	var n int
	if err := conf.LoadInto(&n); err == nil {
		t.Fatal("non-struct")
	}
}

func TestMustLoadPanics(t *testing.T) {
	t.Parallel()
	defer func() {
		r := recover()
		err, ok := r.(error)
		if !ok || !strings.Contains(err.Error(), "required") {
			t.Fatalf("panic = %#v", r)
		}
	}()
	type config struct {
		N int `conf:"required"`
	}
	conf.MustLoad[config](conf.FromMap(nil))
}

func TestParallelFromMap(t *testing.T) {
	t.Parallel()
	type config struct{ N int }
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			cfg, err := conf.Load[config](conf.FromMap(map[string]string{
				"N": strconv.Itoa(i),
			}))
			if err != nil || cfg.N != i {
				t.Errorf("i=%d cfg=%#v err=%v", i, cfg, err)
			}
		}(i)
	}
	wg.Wait()
}

func TestProcessEnvironment(t *testing.T) {
	const key = "GROUNDWORK_CONF_IT_PORT"
	t.Setenv(key, "7070")
	type config struct {
		Port int `env:"/GROUNDWORK_CONF_IT_PORT"`
	}
	cfg, err := conf.Load[config]()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Port != 7070 {
		t.Fatalf("port %d", cfg.Port)
	}

	t.Setenv("GROUNDWORK_STRICT_IT_PORT", "1")
	t.Setenv("GROUNDWORK_STRICT_IT_TYPO", "1")
	type strictConfig struct {
		Port int
	}
	_, err = conf.Load[strictConfig](conf.Prefix("GROUNDWORK_STRICT_IT"), conf.Strict())
	if err == nil || !strings.Contains(err.Error(), "GROUNDWORK_STRICT_IT_TYPO") {
		t.Fatal(err)
	}
	_, err = conf.Load[strictConfig](conf.Strict())
	if err == nil || !strings.Contains(err.Error(), "prefix") {
		t.Fatal(err)
	}
}

func TestLastOptionWins(t *testing.T) {
	t.Parallel()
	type config struct{ N int }
	cfg, err := conf.Load[config](
		conf.Prefix("A"),
		conf.Prefix("B"),
		conf.FromMap(map[string]string{"A_N": "1", "B_N": "2"}),
	)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.N != 2 {
		t.Fatalf("n = %d", cfg.N)
	}
}

// Ensure texty satisfies the interface at compile time.
var _ encoding.TextUnmarshaler = (*texty)(nil)
