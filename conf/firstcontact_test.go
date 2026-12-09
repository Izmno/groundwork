package conf_test

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"
)

// missingDBURL is the Load error when ORDERS_DB_URL is unset.
const missingDBURL = "conf: 1 problem\n  - ORDERS_DB_URL (DB.URL): required variable is not set"

// canonicalFields is the single Config the first-contact materials share.
var canonicalFields = []fieldSig{
	{name: "Port", typ: "int", tag: `default:"8080"`},
	{name: "LogLevel", typ: "slog.Level", tag: `default:"info"`},
	{name: "Timeout", typ: "time.Duration", tag: `default:"5s"`},
	{name: "DB", typ: "struct", nested: []fieldSig{
		{name: "URL", typ: "string", tag: `conf:"required,secret"`},
	}},
}

func TestReadmeFirstScreen(t *testing.T) {
	root := moduleRoot(t)
	md := readFile(t, filepath.Join(root, "README.md"))
	screen := firstScreen(t, md)

	fences := markdownFences(screen)
	if len(fences) != 2 {
		t.Fatalf("first screen has %d code blocks, want the Go snippet and the shell snippet", len(fences))
	}
	if fences[0].lang != "go" {
		t.Fatalf("first code block language = %q, want go", fences[0].lang)
	}
	if fences[1].lang != "shell" && fences[1].lang != "sh" && fences[1].lang != "bash" {
		t.Fatalf("second code block language = %q, want a shell snippet", fences[1].lang)
	}
	if !strings.Contains(fences[1].body, "ORDERS_PORT=9090") || !strings.Contains(fences[1].body, "ORDERS_DB_URL=postgres://db/orders") {
		t.Fatal("shell snippet does not show a successful load with ORDERS_PORT=9090 and ORDERS_DB_URL=postgres://db/orders")
	}
	if !strings.Contains(fences[1].body, missingDBURL) {
		t.Fatalf("shell snippet missing-variable text =\n%s\nwant\n%s", fences[1].body, missingDBURL)
	}
	exampleOut := exampleOutput(t, filepath.Join(root, "conf/example_test.go"), "Example")
	if !strings.Contains(exampleOut, missingDBURL) {
		t.Fatalf("Example output =\n%s\nwant the missing-variable error", exampleOut)
	}
	for _, line := range []string{"Port 9090", "LogLevel INFO", "Timeout 5s", "DB URL postgres://db/orders"} {
		if !strings.Contains(exampleOut, line) {
			t.Fatalf("Example output missing %q\n%s", line, exampleOut)
		}
	}

	left := stripFences(screen)
	var lines []string
	for _, line := range strings.Split(left, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	if len(lines) != 5 {
		t.Fatalf("first screen outside the two snippets = %q, want one intro line and four rules", lines)
	}
	if strings.HasPrefix(strings.TrimSpace(lines[0]), "-") {
		t.Fatalf("intro = %q, want one line of prose", lines[0])
	}
	rules := []struct{ name, needle string }{
		{"names", "UPPER_SNAKE_CASE"},
		{"values", "zero value"},
		{"required and secret", "NAME_FILE"},
		{"mistakes", "Mistakes fail loudly"},
	}
	for i, rule := range rules {
		line := lines[i+1]
		if !strings.HasPrefix(strings.TrimSpace(line), "-") {
			t.Fatalf("rule %d = %q, want a bullet", i+1, line)
		}
		if !strings.Contains(line, rule.needle) {
			t.Fatalf("rule %q missing %q in %q", rule.name, rule.needle, line)
		}
	}
	if !strings.Contains(lines[1], "ORDERS_DB_URL") || !strings.Contains(lines[1], `env:"NAME"`) {
		t.Fatalf("names rule = %q", lines[1])
	}
	if !strings.Contains(lines[2], "default") {
		t.Fatalf("values rule = %q", lines[2])
	}
	if !strings.Contains(lines[3], "required") || !strings.Contains(lines[3], "secret") {
		t.Fatalf("required/secret rule = %q", lines[3])
	}
	if !strings.Contains(lines[4], "every problem") {
		t.Fatalf("mistakes rule = %q", lines[4])
	}

	lower := strings.ToLower(screen)
	for _, banned := range []string{
		"notempty",
		"httpserver",
		"dburl",
		"camel case",
		"acronym",
		`env:"-"`,
		`env:",inline"`,
		"withprefix",
		"confdoc",
		"| --- |",
	} {
		if strings.Contains(lower, banned) {
			t.Fatalf("first screen contains %q, which belongs after Going further or in godoc", banned)
		}
	}
}

func TestGoingFurther(t *testing.T) {
	md := readFile(t, filepath.Join(moduleRoot(t), "README.md"))
	body := goingFurther(t, md)
	heads := regexp.MustCompile(`(?m)^### .+$`).FindAllString(body, -1)
	if len(heads) != 6 {
		t.Fatalf("Going further has %d subsections %q, want 6", len(heads), heads)
	}
	for _, name := range []string{
		"FromMap",
		"Describe",
		"Validate() error",
		"Markdown",
		"DotEnv",
		"WithDecoder",
		"TextUnmarshaler",
		"Strict",
	} {
		if !strings.Contains(body, name) {
			t.Errorf("Going further does not mention %s", name)
		}
	}
	for _, banned := range []string{"confdoc", "WithPrefix"} {
		if strings.Contains(md, banned) {
			t.Errorf("README names %s", banned)
		}
	}
}

func TestCanonicalNoDrift(t *testing.T) {
	root := moduleRoot(t)
	md := readFile(t, filepath.Join(root, "README.md"))
	for i, fence := range markdownFences(md) {
		if fence.lang != "go" || !strings.Contains(fence.body, "type Config struct") {
			continue
		}
		checkCanonical(t, fmt.Sprintf("README go block %d", i+1), fence.body)
	}
	for i, block := range commentCodeBlocks(t, filepath.Join(root, "conf/doc.go")) {
		if strings.Contains(block, "type Config struct") {
			checkCanonical(t, fmt.Sprintf("conf/doc.go block %d", i+1), block)
		}
	}
	for i, block := range commentCodeBlocks(t, filepath.Join(root, "app/doc.go")) {
		if strings.Contains(block, "type Config struct") {
			checkCanonical(t, fmt.Sprintf("app/doc.go block %d", i+1), block)
		}
	}
	checkCanonical(t, "quickstart", readFile(t, filepath.Join(root, "examples/quickstart/main.go")))

	examplePath := filepath.Join(root, "conf/example_test.go")
	exampleSrc := readFile(t, examplePath)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, examplePath, exampleSrc, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		start := fset.Position(fn.Pos()).Offset
		end := fset.Position(fn.End()).Offset
		body := exampleSrc[start:end]
		if !strings.Contains(body, "type Config struct") {
			continue
		}
		checkCanonical(t, fn.Name.Name, body)
	}
}

func TestPackageDocOpening(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, "conf/doc.go")
	raw := rawPackageComment(t, path)
	viaDoc := goDocPackage(t, filepath.Join(root, "conf"), modulePath(t, root)+"/conf")

	for _, docText := range []struct{ name, text string }{{"source", dedentTabs(raw)}, {"go/doc", dedentTabs(viaDoc)}} {
		if !strings.Contains(docText.text, "type Config struct") {
			t.Fatalf("%s package comment missing the canonical example", docText.name)
		}
		if !strings.Contains(docText.text, missingDBURL) {
			t.Fatalf("%s package comment missing the unset ORDERS_DB_URL error\n%s", docText.name, docText.text[:min(400, len(docText.text))])
		}
		ex := strings.Index(docText.text, "type Config struct")
		errAt := strings.Index(docText.text, missingDBURL)
		if ex > errAt {
			t.Fatalf("%s: canonical example must come before the missing-variable error", docText.name)
		}
	}

	names := strings.Index(raw, "\n# Names\n")
	tags := strings.Index(raw, "\n# Tags\n")
	values := strings.Index(raw, "\n# Values\n")
	acronyms := strings.Index(raw, "\n# Acronyms\n")
	empty := strings.Index(raw, "\n# Empty values\n")
	if names < 0 || tags < 0 || values < 0 || acronyms < 0 || empty < 0 {
		t.Fatalf("package comment headings: Names=%d Tags=%d Values=%d Acronyms=%d Empty=%d", names, tags, values, acronyms, empty)
	}
	if names >= tags || tags >= values || values >= acronyms || values >= empty {
		t.Fatal("package comment must open with Names, Tags, and Values before acronyms or empty values")
	}
	if strings.Index(raw, "type Config struct") > names {
		t.Fatal("canonical example must come before # Names")
	}
	if strings.Index(raw, missingDBURL) > names {
		t.Fatal("missing-variable error must come before # Names")
	}

	valuesBody := raw[values:acronyms]
	for _, phrase := range []string{"set variable wins", "default", "zero value", "required", "secret", "NAME_FILE"} {
		if !strings.Contains(valuesBody, phrase) {
			t.Errorf("# Values missing %q", phrase)
		}
	}
	if strings.Contains(valuesBody, "notempty") || strings.Contains(valuesBody, "HTTPServer") || strings.Contains(valuesBody, "camel case") {
		t.Fatal("# Values includes the acronym list or the notempty matrix")
	}

	tagsBody := raw[tags:values]
	for _, row := range []string{
		`env:"NAME"`,
		`env:"/NAME"`,
		`env:"-"`,
		`env:",inline"`,
		`default:"..."`,
		`conf:"required,notempty,secret"`,
		`desc:"..."`,
		`sep:","`,
		`kv:":"`,
	} {
		if !strings.Contains(tagsBody, row) {
			t.Errorf("# Tags missing %s", row)
		}
	}
	if !strings.Contains(raw[acronyms:empty], "HTTPServer") || !strings.Contains(raw[acronyms:empty], "DBURL") {
		t.Fatal("# Acronyms does not document how field names are split")
	}
	matrix := raw[empty:]
	for _, phrase := range []string{"notempty rejects", "satisfies notempty", "string of spaces is not empty"} {
		if !strings.Contains(matrix, phrase) {
			t.Errorf("# Empty values missing %q", phrase)
		}
	}
}

func TestGoDocRetainsContract(t *testing.T) {
	root := moduleRoot(t)
	cmd := exec.Command("go", "doc", "-all", "./conf")
	cmd.Dir = root
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("go doc: %v\n%s", err, out)
	}
	text := string(out)
	for _, phrase := range []string{
		"required",
		"notempty",
		"secret",
		"NAME_FILE",
		`env:"NAME"`,
		`env:"/NAME"`,
		"default",
		"Strict",
	} {
		if !strings.Contains(text, phrase) {
			t.Errorf("go doc ./conf missing %s", phrase)
		}
	}
}

func TestSnippetsCompile(t *testing.T) {
	root := moduleRoot(t)
	md := readFile(t, filepath.Join(root, "README.md"))
	var n int
	for i, fence := range markdownFences(md) {
		if fence.lang != "go" {
			continue
		}
		n++
		compileSnippet(t, root, fmt.Sprintf("README go block %d", i+1), fence.body, true)
	}
	if n == 0 {
		t.Fatal("README has no Go snippets")
	}
	for _, path := range []string{
		filepath.Join(root, "conf/doc.go"),
		filepath.Join(root, "app/doc.go"),
	} {
		for i, block := range commentCodeBlocks(t, path) {
			compileSnippet(t, root, fmt.Sprintf("%s block %d", filepath.Base(path), i+1), block, false)
		}
	}
}

func TestReadmeLinks(t *testing.T) {
	md := readFile(t, filepath.Join(moduleRoot(t), "README.md"))
	urls := httpURLs(md)
	if len(urls) == 0 {
		t.Fatal("README has no HTTP(S) links to check")
	}
	client := &http.Client{Timeout: 30 * time.Second}
	for _, u := range urls {
		var resp *http.Response
		var err error
		for try := 0; try < 3; try++ {
			resp, err = client.Get(u)
			if err == nil && resp.StatusCode < 500 {
				break
			}
			if resp != nil {
				resp.Body.Close()
				resp = nil
			}
		}
		if err != nil {
			t.Errorf("GET %s: %v", u, err)
			continue
		}
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		if resp.StatusCode < 200 || resp.StatusCode >= 400 {
			t.Errorf("GET %s: status %d, want 2xx or 3xx", u, resp.StatusCode)
		}
	}
}

func TestQuickstart(t *testing.T) {
	root := moduleRoot(t)
	path := filepath.Join(root, "examples/quickstart/main.go")
	src := readFile(t, path)
	checkCanonical(t, "quickstart", src)
	f := mustParse(t, path, src)
	var sawMain, sawLoad, sawRun bool
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		switch callName(call.Fun) {
		case "Main":
			sawMain = true
		case "Load":
			sawLoad = true
		case "Run":
			sawRun = true
		}
		return true
	})
	if !sawMain || !sawLoad || !sawRun {
		t.Fatalf("quickstart Main=%v Load=%v Run=%v", sawMain, sawLoad, sawRun)
	}
	cmd := exec.Command("go", "build", "-o", os.DevNull, "./examples/quickstart")
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build ./examples/quickstart: %v\n%s", err, out)
	}
}

func TestDocsOnlyAPI(t *testing.T) {
	root := moduleRoot(t)
	for _, pkg := range []string{"conf", "app"} {
		cmd := exec.Command("go", "doc", "-short", "./"+pkg)
		cmd.Dir = root
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("go doc -short %s: %v\n%s", pkg, err, out)
		}
		want := readFile(t, filepath.Join(root, "testdata/doc-api", pkg+".txt"))
		got := normalizeNewlines(string(out))
		want = normalizeNewlines(want)
		if got != want {
			t.Fatalf("%s exported API changed:\n%s", pkg, unified(want, got))
		}
	}
}

func TestHeadlineExamples(t *testing.T) {
	root := moduleRoot(t)
	src := confTestSources(t, root)
	funcs := exampleFuncs(src)
	for _, name := range []string{
		"Example",
		"ExampleLoad_testing",
		"ExampleDescribe",
		"ExampleValidator",
		"ExampleWithDecoder",
		"ExampleMarkdown",
		"ExampleDotEnv",
	} {
		body, ok := funcs[name]
		if !ok {
			t.Errorf("missing %s", name)
			continue
		}
		switch name {
		case "Example":
			if !strings.Contains(body, "FromMap") || !strings.Contains(body, `Prefix("orders")`) {
				t.Errorf("%s must use FromMap and Prefix(\"orders\")", name)
			}
		case "ExampleLoad_testing":
			if !strings.Contains(body, "FromMap") {
				t.Errorf("%s must use FromMap", name)
			}
			for _, banned := range []string{"Setenv", "Unsetenv", "Clearenv"} {
				if strings.Contains(body, banned) {
					t.Errorf("%s mutates the process environment via %s", name, banned)
				}
			}
		case "ExampleDescribe":
			if !strings.Contains(body, "Describe[Config]") || !strings.Contains(body, `Prefix("orders")`) {
				t.Errorf("%s must call Describe[Config](Prefix(\"orders\"))", name)
			}
			out := exampleOutput(t, filepath.Join(root, "conf/example_test.go"), name)
			for _, env := range []string{"ORDERS_PORT", "ORDERS_LOG_LEVEL", "ORDERS_TIMEOUT", "ORDERS_DB_URL"} {
				if !strings.Contains(out, env) {
					t.Errorf("%s output missing %s\n%s", name, env, out)
				}
			}
			if !strings.Contains(out, "ORDERS_DB_URL (DB.URL) required secret") {
				t.Errorf("%s output does not mark DB.URL required and secret\n%s", name, out)
			}
		case "ExampleValidator":
			if !strings.Contains(src, "func (p portPolicy) Validate() error") {
				t.Errorf("%s has no Validate method for Load to report", name)
			}
		case "ExampleWithDecoder":
			if !strings.Contains(body, "WithDecoder") {
				t.Errorf("%s must call WithDecoder", name)
			}
		case "ExampleMarkdown":
			if !strings.Contains(body, "Markdown") {
				t.Errorf("%s must call Markdown", name)
			}
		case "ExampleDotEnv":
			if !strings.Contains(body, "DotEnv") {
				t.Errorf("%s must call DotEnv", name)
			}
		}
	}
	if _, ok := funcs["ExampleLoad_notEmpty"]; ok {
		t.Fatal("ExampleLoad_notEmpty is a headline example; notempty stays in tests")
	}
	if _, ok := funcs["ExampleLoad"]; ok {
		t.Fatal("ExampleLoad was replaced by Example and ExampleLoad_testing")
	}
	notEmptySrc := readFile(t, filepath.Join(root, "conf/notempty_test.go"))
	if !strings.Contains(notEmptySrc, "func TestNotEmpty") {
		t.Fatal("notempty contract tests are missing")
	}
}

type fence struct {
	lang string
	body string
}

type fieldSig struct {
	name   string
	typ    string
	tag    string
	nested []fieldSig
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

func modulePath(t *testing.T, root string) string {
	t.Helper()
	text := readFile(t, filepath.Join(root, "go.mod"))
	line, _, _ := strings.Cut(text, "\n")
	fields := strings.Fields(line)
	if len(fields) != 2 || fields[0] != "module" {
		t.Fatalf("go.mod module line = %q", line)
	}
	return fields[1]
}

func goVersion(t *testing.T, root string) string {
	t.Helper()
	text := readFile(t, filepath.Join(root, "go.mod"))
	for _, line := range strings.Split(text, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[0] == "go" {
			return fields[1]
		}
	}
	t.Fatal("go.mod has no go line")
	return ""
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func firstScreen(t *testing.T, md string) string {
	t.Helper()
	const start = "## conf\n"
	i := strings.Index(md, start)
	if i < 0 {
		t.Fatal("README has no ## conf heading")
	}
	rest := md[i+len(start):]
	loc := regexp.MustCompile(`(?m)^#{1,6} Going further\s*$`).FindStringIndex(rest)
	if loc == nil {
		t.Fatal("README has no Going further heading")
	}
	return rest[:loc[0]]
}

func goingFurther(t *testing.T, md string) string {
	t.Helper()
	loc := regexp.MustCompile(`(?m)^#{1,6} Going further\s*$`).FindStringIndex(md)
	if loc == nil {
		t.Fatal("README has no Going further heading")
	}
	rest := md[loc[1]:]
	next := regexp.MustCompile(`(?m)^## [^#]`).FindStringIndex(rest)
	if next == nil {
		return rest
	}
	return rest[:next[0]]
}

func markdownFences(md string) []fence {
	re := regexp.MustCompile("(?s)```([A-Za-z0-9]*)\n(.*?)```")
	var out []fence
	for _, m := range re.FindAllStringSubmatch(md, -1) {
		out = append(out, fence{lang: m[1], body: m[2]})
	}
	return out
}

func stripFences(md string) string {
	re := regexp.MustCompile("(?s)```[A-Za-z0-9]*\n.*?```")
	return re.ReplaceAllString(md, "")
}

func httpURLs(md string) []string {
	re := regexp.MustCompile(`https?://[^\s)<>\]]+`)
	seen := map[string]bool{}
	var out []string
	for _, u := range re.FindAllString(md, -1) {
		u = strings.TrimRight(u, ".,;:")
		if seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

func checkCanonical(t *testing.T, name, src string) {
	t.Helper()
	f := parseSnippet(t, name, src)
	var configs [][]fieldSig
	ast.Inspect(f, func(n ast.Node) bool {
		ts, ok := n.(*ast.TypeSpec)
		if !ok || ts.Name.Name != "Config" {
			return true
		}
		st, ok := ts.Type.(*ast.StructType)
		if !ok {
			return true
		}
		configs = append(configs, structFields(st))
		return true
	})
	if len(configs) == 0 {
		t.Fatalf("%s: no Config struct", name)
	}
	for i, got := range configs {
		if diff := fieldsDiff(canonicalFields, got); diff != "" {
			t.Fatalf("%s Config %d:\n%s", name, i+1, diff)
		}
	}
	prefixes := prefixLiterals(f)
	if len(prefixes) == 0 {
		t.Fatalf("%s: no Prefix argument", name)
	}
	for _, p := range prefixes {
		if p != "orders" {
			t.Fatalf("%s: Prefix(%q), want Prefix(\"orders\")", name, p)
		}
	}
}

func parseSnippet(t *testing.T, name, src string) *ast.File {
	t.Helper()
	module := modulePath(t, moduleRoot(t))
	wrapped, ok := wrapSnippet(src, module)
	if !ok {
		t.Fatalf("%s: snippet does not parse", name)
	}
	return mustParse(t, name+".go", wrapped)
}

func structFields(st *ast.StructType) []fieldSig {
	if st.Fields == nil {
		return nil
	}
	var out []fieldSig
	for _, f := range st.Fields.List {
		name := ""
		if len(f.Names) == 1 {
			name = f.Names[0].Name
		}
		sig := fieldSig{name: name, typ: exprString(f.Type)}
		if f.Tag != nil {
			tag, err := strconv.Unquote(f.Tag.Value)
			if err != nil {
				sig.tag = f.Tag.Value
			} else {
				sig.tag = tag
			}
		}
		if nested, ok := f.Type.(*ast.StructType); ok {
			sig.typ = "struct"
			sig.nested = structFields(nested)
		}
		out = append(out, sig)
	}
	return out
}

func fieldsDiff(want, got []fieldSig) string {
	if len(want) != len(got) {
		return fmt.Sprintf("fields = %s, want %s", formatFields(got), formatFields(want))
	}
	var b strings.Builder
	for i := range want {
		if want[i].name != got[i].name || want[i].typ != got[i].typ || want[i].tag != got[i].tag {
			fmt.Fprintf(&b, "field %d = %s %s %q, want %s %s %q\n", i, got[i].name, got[i].typ, got[i].tag, want[i].name, want[i].typ, want[i].tag)
		}
		if nested := fieldsDiff(want[i].nested, got[i].nested); nested != "" {
			fmt.Fprintf(&b, "%s: %s", want[i].name, nested)
		}
	}
	return b.String()
}

func formatFields(fields []fieldSig) string {
	var parts []string
	for _, f := range fields {
		parts = append(parts, f.name+" "+f.typ)
	}
	return strings.Join(parts, ", ")
}

func exprString(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return exprString(e.X) + "." + e.Sel.Name
	case *ast.StarExpr:
		return "*" + exprString(e.X)
	case *ast.StructType:
		return "struct"
	default:
		return fmt.Sprintf("%T", e)
	}
}

func prefixLiterals(f *ast.File) []string {
	var out []string
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || callName(call.Fun) != "Prefix" || len(call.Args) != 1 {
			return true
		}
		lit, ok := call.Args[0].(*ast.BasicLit)
		if !ok || lit.Kind != token.STRING {
			return true
		}
		s, err := strconv.Unquote(lit.Value)
		if err != nil {
			return true
		}
		out = append(out, s)
		return true
	})
	return out
}

func callName(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.SelectorExpr:
		return e.Sel.Name
	case *ast.IndexExpr:
		return callName(e.X)
	case *ast.IndexListExpr:
		return callName(e.X)
	default:
		return ""
	}
}

func rawPackageComment(t *testing.T, path string) string {
	t.Helper()
	src := readFile(t, path)
	f := mustParse(t, path, src)
	if f.Doc == nil {
		t.Fatalf("%s has no package comment", path)
	}
	var b strings.Builder
	for _, c := range f.Doc.List {
		line := strings.TrimPrefix(c.Text, "//")
		line = strings.TrimPrefix(line, " ")
		b.WriteString(line)
		b.WriteByte('\n')
	}
	return b.String()
}

func commentCodeBlocks(t *testing.T, path string) []string {
	t.Helper()
	return codeBlocks(rawPackageComment(t, path))
}

func codeBlocks(comment string) []string {
	var blocks []string
	var cur []string
	flush := func() {
		if len(cur) == 0 {
			return
		}
		var b strings.Builder
		for _, line := range cur {
			b.WriteString(strings.TrimPrefix(line, "\t"))
			b.WriteByte('\n')
		}
		blocks = append(blocks, strings.TrimSpace(b.String()))
		cur = nil
	}
	for _, line := range strings.Split(comment, "\n") {
		if strings.HasPrefix(line, "\t") {
			cur = append(cur, line)
			continue
		}
		flush()
	}
	flush()
	return blocks
}

func goDocPackage(t *testing.T, dir, importPath string) string {
	t.Helper()
	fset := token.NewFileSet()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var files []*ast.File
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatalf("no Go files in %s", dir)
	}
	d, err := doc.NewFromFiles(fset, files, importPath)
	if err != nil {
		t.Fatal(err)
	}
	return d.Doc
}

func exampleOutput(t *testing.T, path, name string) string {
	t.Helper()
	src := readFile(t, path)
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, src, parser.ParseComments)
	if err != nil {
		t.Fatal(err)
	}
	var fn *ast.FuncDecl
	for _, decl := range f.Decls {
		fd, ok := decl.(*ast.FuncDecl)
		if ok && fd.Name.Name == name {
			fn = fd
			break
		}
	}
	if fn == nil {
		t.Fatalf("no func %s", name)
	}
	for _, group := range f.Comments {
		if group.Pos() < fn.Pos() || group.End() > fn.End() {
			continue
		}
		text := group.Text()
		if strings.HasPrefix(text, "Output:") || strings.HasPrefix(text, "Output:\n") {
			text = strings.TrimPrefix(text, "Output:")
			return strings.Trim(text, "\n")
		}
	}
	t.Fatalf("%s has no Output comment", name)
	return ""
}

func exampleFuncs(src string) map[string]string {
	re := regexp.MustCompile(`(?m)^func (Example\w*)\(`)
	matches := re.FindAllStringSubmatchIndex(src, -1)
	out := map[string]string{}
	for i, m := range matches {
		name := src[m[2]:m[3]]
		end := len(src)
		if i+1 < len(matches) {
			end = matches[i+1][0]
		}
		out[name] = src[m[0]:end]
	}
	return out
}

func confTestSources(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "conf")
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		b.WriteString(readFile(t, filepath.Join(dir, e.Name())))
		b.WriteByte('\n')
	}
	return b.String()
}

func mustParse(t *testing.T, name, src string) *ast.File {
	t.Helper()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, name, src, parser.ParseComments)
	if err != nil {
		t.Fatalf("parse %s: %v", name, err)
	}
	return f
}

func compileSnippet(t *testing.T, root, name, snippet string, mustParseGo bool) {
	t.Helper()
	module := modulePath(t, root)
	src, ok := wrapSnippet(snippet, module)
	if !ok {
		if mustParseGo || looksLikeGo(snippet) {
			t.Fatalf("%s looks like Go but does not parse:\n%s", name, snippet)
		}
		return
	}
	f := mustParse(t, name+".go", src)
	for _, im := range f.Imports {
		path, err := strconv.Unquote(im.Path.Value)
		if err != nil {
			t.Fatal(err)
		}
		if !allowedImport(path, module) {
			t.Fatalf("%s imports %s, which is outside this module and the standard library", name, path)
		}
	}
	ast.Inspect(f, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok || callName(call.Fun) != "Main" || len(call.Args) < 2 {
			return true
		}
		for _, arg := range call.Args[1:] {
			ast.Inspect(arg, func(n ast.Node) bool {
				id, ok := n.(*ast.Ident)
				if ok && id.Name == "cfg" {
					t.Fatalf("%s passes cfg to app.Main outside the callback", name)
				}
				return true
			})
		}
		return true
	})
	buildSnippet(t, root, name, src, module)
}

func looksLikeGo(snippet string) bool {
	return strings.Contains(snippet, "func ") ||
		strings.Contains(snippet, "package ") ||
		strings.Contains(snippet, "conf.Load") ||
		strings.Contains(snippet, "app.Main")
}

func wrapSnippet(snippet, module string) (string, bool) {
	snippet = strings.TrimSpace(snippet)
	if strings.Contains(snippet, "package ") && parseOK(snippet) {
		return snippet, true
	}
	imp := importBlock(neededImports(snippet, module))
	pkg := "p"
	if strings.Contains(snippet, "func main(") {
		pkg = "main"
	}
	asDecls := "package " + pkg + "\n" + imp + "\n" + snippet + "\n"
	if parseOK(asDecls) {
		return asDecls, true
	}
	asMain := "package main\n" + imp + "\nfunc main() {\n" + snippet + "\n}\n"
	if parseOK(asMain) {
		return asMain, true
	}
	return "", false
}

func parseOK(src string) bool {
	fset := token.NewFileSet()
	_, err := parser.ParseFile(fset, "snippet.go", src, parser.AllErrors)
	return err == nil
}

func neededImports(snippet, module string) []string {
	type pair struct {
		cond bool
		path string
	}
	checks := []pair{
		{regexp.MustCompile(`\bconf\.`).MatchString(snippet), module + "/conf"},
		{regexp.MustCompile(`\bapp\.`).MatchString(snippet), module + "/app"},
		{regexp.MustCompile(`\bslog\.`).MatchString(snippet), "log/slog"},
		{regexp.MustCompile(`\blog\.`).MatchString(snippet), "log"},
		{regexp.MustCompile(`\btime\.`).MatchString(snippet), "time"},
		{regexp.MustCompile(`\bcontext\.`).MatchString(snippet), "context"},
		{regexp.MustCompile(`\bio\.`).MatchString(snippet), "io"},
		{regexp.MustCompile(`\bfmt\.`).MatchString(snippet), "fmt"},
		{regexp.MustCompile(`\bos\.`).MatchString(snippet), "os"},
		{regexp.MustCompile(`\bstrings\.`).MatchString(snippet), "strings"},
		{regexp.MustCompile(`\berrors\.`).MatchString(snippet), "errors"},
	}
	var out []string
	for _, c := range checks {
		if c.cond && !strings.Contains(snippet, `"`+c.path+`"`) {
			out = append(out, c.path)
		}
	}
	return out
}

func importBlock(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("import (\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "\t%q\n", p)
	}
	b.WriteString(")\n")
	return b.String()
}

func allowedImport(path, module string) bool {
	if path == module || strings.HasPrefix(path, module+"/") {
		return true
	}
	first, _, _ := strings.Cut(path, "/")
	return !strings.Contains(first, ".")
}

func buildSnippet(t *testing.T, root, name, src, module string) {
	t.Helper()
	dir := t.TempDir()
	gomod := fmt.Sprintf("module example.com/snippet\n\ngo %s\n\nrequire %s v0.0.0\n\nreplace %s => %s\n",
		goVersion(t, root), module, module, root)
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "snippet.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"build", "."}
	if strings.Contains(src, "func main(") {
		args = []string{"build", "-o", os.DevNull, "."}
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil || onlyUnused(string(out)) {
		return
	}
	t.Fatalf("%s failed to compile: %v\n%s\n--- source ---\n%s", name, err, out, src)
}

func onlyUnused(out string) bool {
	saw := false
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.Contains(line, "declared and not used") {
			saw = true
			continue
		}
		return false
	}
	return saw
}

func dedentTabs(s string) string {
	var b strings.Builder
	for _, line := range strings.Split(s, "\n") {
		b.WriteString(strings.TrimPrefix(line, "\t"))
		b.WriteByte('\n')
	}
	return b.String()
}

func normalizeNewlines(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.TrimRight(s, "\n") + "\n"
}

func unified(want, got string) string {
	w := strings.Split(strings.TrimRight(want, "\n"), "\n")
	g := strings.Split(strings.TrimRight(got, "\n"), "\n")
	var b bytes.Buffer
	n := len(w)
	if len(g) > n {
		n = len(g)
	}
	for i := 0; i < n; i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			fmt.Fprintf(&b, "- %s\n+ %s\n", wl, gl)
		}
	}
	return b.String()
}
