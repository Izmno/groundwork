package conf

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"unicode"
)

// envTag is the parsed env struct tag. The tag describes only the variable
// name: skip, absolute, an explicit segment, or flatten.
type envTag struct {
	skip      bool
	inline    bool
	absolute  string
	segment   string
	hasName   bool
	wasAbsent bool
}

// emptyEnvTagMsg is the problem text for a present env tag with no value.
// env:",inline" stays valid, including when the name before the comma is blank.
const emptyEnvTagMsg = `empty env tag; remove it, or use env:",inline" to flatten`

func parseEnvTag(tag reflect.StructTag) (envTag, error) {
	raw, ok := tag.Lookup("env")
	if !ok {
		return envTag{wasAbsent: true}, nil
	}
	if strings.TrimSpace(raw) == "" {
		return envTag{}, errors.New(emptyEnvTagMsg)
	}
	if raw == "-" {
		return envTag{skip: true}, nil
	}
	if strings.HasPrefix(raw, "/") {
		if strings.Contains(raw, ",") {
			return envTag{}, fmt.Errorf("absolute env name %q cannot include options", raw)
		}
		name, err := sanitizeEnv(strings.TrimPrefix(raw, "/"))
		if err != nil {
			return envTag{}, fmt.Errorf("absolute env name: %w", err)
		}
		return envTag{absolute: name}, nil
	}
	name, opt, hasOpt := strings.Cut(raw, ",")
	if hasOpt {
		opt = strings.TrimSpace(opt)
		if opt != "inline" {
			return envTag{}, fmt.Errorf("unknown env option %q", opt)
		}
		if strings.TrimSpace(name) != "" {
			return envTag{}, errors.New("env option inline cannot be combined with a name")
		}
		if strings.Contains(opt, ",") || strings.Count(raw, ",") > 1 {
			return envTag{}, fmt.Errorf("unknown env option in %q", raw)
		}
		return envTag{inline: true}, nil
	}
	seg, err := sanitizeEnv(name)
	if err != nil {
		return envTag{}, fmt.Errorf("env name: %w", err)
	}
	return envTag{segment: seg, hasName: true}, nil
}

// confFlags is the parsed conf tag. Add a behavior flag by extending
// parseConfTag; do not overload env, default, or desc.
//
// notempty is one word. There is no nonempty or non-empty alias.
type confFlags struct {
	required bool
	notEmpty bool
	secret   bool
}

func parseConfTag(tag reflect.StructTag) (confFlags, error) {
	raw, ok := tag.Lookup("conf")
	if !ok || raw == "" {
		return confFlags{}, nil
	}
	var f confFlags
	for _, part := range strings.Split(raw, ",") {
		name := strings.TrimSpace(part)
		if name == "" {
			continue
		}
		switch name {
		case "required":
			f.required = true
		case "notempty":
			f.notEmpty = true
		case "secret":
			f.secret = true
		default:
			return confFlags{}, fmt.Errorf("unknown conf flag %q", name)
		}
	}
	return f, nil
}

func sanitizeEnv(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", errors.New("name is empty")
	}
	s = strings.ReplaceAll(s, "-", "_")
	s = strings.ToUpper(s)
	for _, r := range s {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		return "", fmt.Errorf("name %q contains %q", s, r)
	}
	if strings.Trim(s, "_") == "" {
		return "", fmt.Errorf("name %q has no letters or digits", s)
	}
	return s, nil
}

func normalizePrefix(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", nil
	}
	p = strings.ReplaceAll(p, "-", "_")
	p = strings.ToUpper(p)
	p = strings.Trim(p, "_")
	if p == "" {
		return "", errors.New("prefix is empty")
	}
	for _, r := range p {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			continue
		}
		return "", fmt.Errorf("prefix contains %q", r)
	}
	return p, nil
}
