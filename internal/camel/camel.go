// Package camel splits Go identifiers into words for environment variable names.
package camel

import (
	"strings"
	"unicode"
	"unicode/utf8"
)

// acronyms are well-known all-caps tokens. An all-caps run is divided only
// when it is a concatenation of these tokens, so DBURL becomes DB and URL
// while an unknown run such as CUSTOM stays intact. Longest match wins.
// HTTPServer does not need this list: the lower-case tail supplies the boundary.
var acronyms = prepareAcronyms([]string{
	"HTTPS", "HTTP", "GRPC", "UUID", "JSON", "HTML", "SMTP",
	"SSH", "TLS", "SSL", "TCP", "UDP", "DNS", "URL", "URI",
	"SQL", "API", "JWT", "CPU", "TTL", "RPC", "SDK", "CLI",
	"PID", "UID", "GID", "AWS", "GCP", "QPS", "SLA", "IAM",
	"EOF", "XML", "ACL", "REST", "DB", "ID", "IP", "IO",
})

func prepareAcronyms(in []string) []string {
	// Longest first so HTTPS wins over HTTP. Equal lengths are alphabetical.
	for i := 1; i < len(in); i++ {
		j := i
		for j > 0 && lessAcronym(in[j], in[j-1]) {
			in[j], in[j-1] = in[j-1], in[j]
			j--
		}
	}
	return in
}

func lessAcronym(a, b string) bool {
	if len(a) != len(b) {
		return len(a) > len(b)
	}
	return a < b
}

// Split divides a Go identifier into words.
//
//	HTTPServer        -> HTTP, Server
//	DBURL             -> DB, URL
//	ReadHeaderTimeout -> Read, Header, Timeout
//	S3Bucket          -> S3, Bucket
//	UserID            -> User, ID
//	IDs               -> IDs
//
// Underscores are separators. A trailing lowercase "s" stays on the acronym
// (IDs, URLs) instead of stealing its last capital.
func Split(name string) []string {
	if name == "" {
		return nil
	}
	var out []string
	for _, part := range strings.Split(name, "_") {
		if part == "" {
			continue
		}
		out = append(out, splitCamel(part)...)
	}
	return out
}

// EnvSegment is the environment-variable segment for one field name.
// Words are uppercased and joined with underscores: HTTPServer -> HTTP_SERVER.
func EnvSegment(name string) string {
	parts := Split(name)
	if len(parts) == 0 {
		return ""
	}
	for i, p := range parts {
		parts[i] = strings.ToUpper(p)
	}
	return strings.Join(parts, "_")
}

type kind int

const (
	kindOther kind = iota
	kindLower
	kindUpper
	kindDigit
)

type piece struct {
	k kind
	r []rune
}

func splitCamel(name string) []string {
	var pieces []piece
	for _, r := range name {
		k := classify(r)
		if k == kindOther {
			pieces = append(pieces, piece{k: kindOther})
			continue
		}
		if n := len(pieces); n > 0 && pieces[n-1].k == k {
			pieces[n-1].r = append(pieces[n-1].r, r)
			continue
		}
		pieces = append(pieces, piece{k: k, r: []rune{r}})
	}

	var words []string
	for i := 0; i < len(pieces); i++ {
		p := pieces[i]
		if p.k == kindOther || len(p.r) == 0 {
			continue
		}
		if p.k == kindUpper && i+1 < len(pieces) && pieces[i+1].k == kindLower {
			lower := pieces[i+1].r
			// IDs / URLs: keep the acronym whole and attach the plural s.
			if len(p.r) > 1 && len(lower) == 1 && (lower[0] == 's' || lower[0] == 'S') {
				words = append(words, string(p.r)+string(lower))
				i++
				continue
			}
			head := p.r[:len(p.r)-1]
			last := p.r[len(p.r)-1]
			if len(head) > 0 {
				words = append(words, string(head))
			}
			pieces[i+1].r = append([]rune{last}, lower...)
			continue
		}
		if p.k == kindDigit && len(words) > 0 {
			words[len(words)-1] += string(p.r)
			continue
		}
		words = append(words, string(p.r))
	}

	var out []string
	for _, w := range words {
		if w == "" {
			continue
		}
		if allUpper(w) {
			if parts, ok := segmentAcronyms(w); ok && len(parts) > 1 {
				out = append(out, parts...)
				continue
			}
		}
		out = append(out, w)
	}
	return out
}

func classify(r rune) kind {
	switch {
	case unicode.IsDigit(r):
		return kindDigit
	case unicode.IsUpper(r):
		return kindUpper
	case unicode.IsLower(r):
		return kindLower
	default:
		return kindOther
	}
}

func allUpper(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !unicode.IsUpper(r) {
			return false
		}
	}
	return true
}

// segmentAcronyms reports whether s is one or more known acronyms back to back.
func segmentAcronyms(s string) ([]string, bool) {
	if s == "" {
		return nil, true
	}
	for _, a := range acronyms {
		if len(a) > len(s) || !strings.HasPrefix(s, a) {
			continue
		}
		rest, ok := segmentAcronyms(s[len(a):])
		if !ok {
			continue
		}
		return append([]string{a}, rest...), true
	}
	return nil, false
}

// Sanity check used by tests in this package; kept here so the acronym list
// stays valid UTF-8 without a second copy of the data.
func validAcronyms() bool {
	for _, a := range acronyms {
		if !utf8.ValidString(a) || a == "" || strings.ToUpper(a) != a {
			return false
		}
	}
	return true
}
