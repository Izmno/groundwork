package conf

import (
	"strings"
	"testing"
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
	if !byPath["Ptr"].NotEmpty || byPath["Ptr"].Type != "*string" {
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
