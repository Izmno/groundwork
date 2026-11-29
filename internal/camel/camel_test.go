package camel

import (
	"reflect"
	"testing"
)

func TestSplit(t *testing.T) {
	t.Parallel()
	tests := []struct {
		in   string
		want []string
	}{
		{in: "HTTPServer", want: []string{"HTTP", "Server"}},
		{in: "DBURL", want: []string{"DB", "URL"}},
		{in: "ReadHeaderTimeout", want: []string{"Read", "Header", "Timeout"}},
		{in: "UserID", want: []string{"User", "ID"}},
		{in: "APIKey", want: []string{"API", "Key"}},
		{in: "URLValue", want: []string{"URL", "Value"}},
		{in: "HTTPSProxy", want: []string{"HTTPS", "Proxy"}},
		{in: "S3Bucket", want: []string{"S3", "Bucket"}},
		{in: "HTTP2Server", want: []string{"HTTP2", "Server"}},
		{in: "IDs", want: []string{"IDs"}},
		{in: "URLs", want: []string{"URLs"}},
		{in: "HTTPServers", want: []string{"HTTP", "Servers"}},
		{in: "ID", want: []string{"ID"}},
		{in: "URL", want: []string{"URL"}},
		{in: "A", want: []string{"A"}},
		{in: "Port", want: []string{"Port"}},
		{in: "CUSTOM", want: []string{"CUSTOM"}},
		{in: "HTTP_Server", want: []string{"HTTP", "Server"}},
		{in: "MyDBURL", want: []string{"My", "DB", "URL"}},
		{in: "JSONAPI", want: []string{"JSON", "API"}},
		{in: "OAuth", want: []string{"O", "Auth"}},
		{in: "", want: nil},
	}
	if !validAcronyms() {
		t.Fatal("acronym list is invalid")
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) {
			t.Parallel()
			got := Split(tt.in)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("Split(%q) = %#v, want %#v", tt.in, got, tt.want)
			}
		})
	}
}

func TestEnvSegment(t *testing.T) {
	t.Parallel()
	tests := map[string]string{
		"HTTPServer":        "HTTP_SERVER",
		"DBURL":             "DB_URL",
		"ReadHeaderTimeout": "READ_HEADER_TIMEOUT",
		"UserID":            "USER_ID",
		"S3Bucket":          "S3_BUCKET",
		"IDs":               "IDS",
	}
	for in, want := range tests {
		t.Run(in, func(t *testing.T) {
			t.Parallel()
			if got := EnvSegment(in); got != want {
				t.Fatalf("EnvSegment(%q) = %q, want %q", in, got, want)
			}
		})
	}
}
