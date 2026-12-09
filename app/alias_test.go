package app

import (
	"bytes"
	"fmt"
	"go/ast"
	"go/doc"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// removedAliasName is the deprecated alias that must not be declared.
// The pieces stay separate so this file does not contain that name.
func removedAliasName() string { return "Stop" + "Timouter" }

func TestRemovedAliasIsUndocumented(t *testing.T) {
	t.Parallel()
	name := removedAliasName()
	out, err := goDoc(t, modulePath(t)+"/app."+name)
	if err == nil {
		t.Fatalf("go doc %s succeeded:\n%s", name, out)
	}
	if documentsIdentifier(out, name) {
		t.Fatalf("go doc still documents %s:\n%s", name, out)
	}

	all, err := goDoc(t, "-all", "./app")
	if err != nil {
		t.Fatalf("go doc -all ./app: %v\n%s", err, all)
	}
	if strings.Contains(all, name) {
		t.Fatalf("go doc -all ./app mentions %s", name)
	}
}

func TestStopTimeouterGodocKeepsItsMeaning(t *testing.T) {
	t.Parallel()
	out, err := goDoc(t, modulePath(t)+"/app.StopTimeouter")
	if err != nil {
		t.Fatalf("go doc StopTimeouter: %v\n%s", err, out)
	}
	flat := strings.Join(strings.Fields(out), " ")
	for _, phrase := range []string{
		"StopTimeout() time.Duration",
		"A positive duration replaces the app-wide stop timeout for that service only, and is also how long Run waits after that deadline before it abandons the call.",
	} {
		if !strings.Contains(flat, phrase) {
			t.Fatalf("godoc missing %q\n%s", phrase, out)
		}
	}
}

func TestRemovedAliasDoesNotCompile(t *testing.T) {
	t.Parallel()
	name := removedAliasName()
	src := `package main

import "MOD/app"

func main() {
	var _ app.` + name + ` = (app.StopTimeouter)(nil)
}
`
	out, err := buildSnippet(t, src)
	if err == nil {
		t.Fatalf("program referring to app.%s compiled", name)
	}
	if !strings.Contains(out, "undefined: app."+name) {
		t.Fatalf("build error %v\n%s", err, out)
	}
}

func TestStopTimeouterStillSatisfied(t *testing.T) {
	t.Parallel()
	src := `package main

import (
	"context"
	"time"

	"MOD/app"
)

type svc struct{}

func (svc) Start(context.Context) error { return nil }
func (svc) Stop(context.Context) error  { return nil }
func (svc) StopTimeout() time.Duration  { return time.Minute }

func main() {
	var _ app.StopTimeouter = (*svc)(nil)
}
`
	if out, err := buildSnippet(t, src); err != nil {
		t.Fatalf("service with StopTimeout does not satisfy StopTimeouter: %v\n%s", err, out)
	}
}

func TestModuleDoesNotMentionRemovedAlias(t *testing.T) {
	t.Parallel()
	needle := []byte(removedAliasName())
	root := moduleRoot(t)
	var hits []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if d.Name() == ".git" || d.Name() == "vendor" {
				return filepath.SkipDir
			}
			return nil
		}
		switch strings.ToLower(filepath.Ext(path)) {
		case ".go", ".md", ".markdown":
		default:
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if !bytes.Contains(body, needle) {
			return nil
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			rel = path
		}
		for i, line := range bytes.Split(body, []byte("\n")) {
			if bytes.Contains(line, needle) {
				hits = append(hits, fmt.Sprintf("%s:%d", rel, i+1))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) > 0 {
		t.Fatalf("found %s in:\n%s", needle, strings.Join(hits, "\n"))
	}
}

func TestAppSurfaceCount(t *testing.T) {
	t.Parallel()
	got := appSurface(t)

	// Top-level identifiers are exported funcs, types, consts, and vars.
	// The removed alias was one type, so app has 33 of them and 7 types.
	// Functions, constants, and variables are the ones from before that removal.
	if got.topLevel() != 33 {
		t.Errorf("top-level identifiers = %d, want 33", got.topLevel())
	}
	want := surface{
		funcs: []string{
			"Fail", "FromCloseFunc", "FromCloser", "FromContextCloser", "Go",
			"Logger", "Main", "New", "RunFunc", "WithDrainDelay", "WithLogger",
			"WithService", "WithSignals", "WithStartTimeout", "WithStopTimeout",
			"WithoutSignals",
		},
		types: []string{
			"App", "Hook", "Option", "PanicError", "Service", "State", "StopTimeouter",
		},
		consts: []string{
			"StateCreated", "StateDraining", "StateRunning", "StateStarting",
			"StateStopped", "StateStopping",
		},
		vars: []string{
			"ErrNilContext", "ErrRunning", "ErrStartupAborted", "ErrStopAbandoned",
		},
		methods: []string{
			"App.Add", "App.AfterStart", "App.AfterStop", "App.BeforeStart",
			"App.BeforeStop", "App.Run", "App.State", "PanicError.Error", "State.String",
		},
		ifaceMethods: []string{
			"Service.Start", "Service.Stop", "StopTimeouter.StopTimeout",
		},
		fields: []string{
			"PanicError.Service", "PanicError.Stack", "PanicError.Value",
		},
	}
	if diff := got.diff(want); diff != "" {
		t.Fatal(diff)
	}
	if slices.Contains(got.types, removedAliasName()) {
		t.Fatalf("type list still contains %s", removedAliasName())
	}
}

type surface struct {
	funcs, types, consts, vars []string
	methods, ifaceMethods      []string
	fields                     []string
}

func (s surface) topLevel() int {
	return len(s.funcs) + len(s.types) + len(s.consts) + len(s.vars)
}

func (s surface) diff(want surface) string {
	var b strings.Builder
	compare := func(label string, got, want []string) {
		got = slices.Clone(got)
		want = slices.Clone(want)
		slices.Sort(got)
		slices.Sort(want)
		if slices.Equal(got, want) {
			return
		}
		fmt.Fprintf(&b, "%s:\n  got  %s\n  want %s\n", label, strings.Join(got, ", "), strings.Join(want, ", "))
	}
	compare("functions", s.funcs, want.funcs)
	compare("types", s.types, want.types)
	compare("constants", s.consts, want.consts)
	compare("variables", s.vars, want.vars)
	compare("methods", s.methods, want.methods)
	compare("interface methods", s.ifaceMethods, want.ifaceMethods)
	compare("struct fields", s.fields, want.fields)
	return b.String()
}

func appSurface(t *testing.T) surface {
	t.Helper()
	dir := filepath.Join(moduleRoot(t), "app")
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
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.ParseComments)
		if err != nil {
			t.Fatal(err)
		}
		if file.Name == nil || file.Name.Name != "app" {
			continue
		}
		files = append(files, file)
	}
	if len(files) == 0 {
		t.Fatal("package app was not parsed")
	}
	d, err := doc.NewFromFiles(fset, files, modulePath(t)+"/app")
	if err != nil {
		t.Fatal(err)
	}
	var s surface
	for _, f := range d.Funcs {
		s.funcs = append(s.funcs, f.Name)
	}
	for _, c := range d.Consts {
		s.consts = append(s.consts, c.Names...)
	}
	for _, v := range d.Vars {
		s.vars = append(s.vars, v.Names...)
	}
	for _, typ := range d.Types {
		s.types = append(s.types, typ.Name)
		for _, f := range typ.Funcs {
			s.funcs = append(s.funcs, f.Name)
		}
		for _, c := range typ.Consts {
			s.consts = append(s.consts, c.Names...)
		}
		for _, v := range typ.Vars {
			s.vars = append(s.vars, v.Names...)
		}
		iface := interfaceMethodNames(typ)
		if iface != nil {
			for _, name := range iface {
				s.ifaceMethods = append(s.ifaceMethods, typ.Name+"."+name)
			}
			continue
		}
		for _, m := range typ.Methods {
			s.methods = append(s.methods, typ.Name+"."+m.Name)
		}
		s.fields = append(s.fields, structFieldNames(typ)...)
	}
	return s
}

func interfaceMethodNames(typ *doc.Type) []string {
	spec := typeSpec(typ)
	if spec == nil {
		return nil
	}
	iface, ok := spec.Type.(*ast.InterfaceType)
	if !ok || iface.Methods == nil {
		return nil
	}
	var names []string
	for _, field := range iface.Methods.List {
		for _, name := range field.Names {
			if name.IsExported() {
				names = append(names, name.Name)
			}
		}
	}
	return names
}

func structFieldNames(typ *doc.Type) []string {
	spec := typeSpec(typ)
	if spec == nil {
		return nil
	}
	st, ok := spec.Type.(*ast.StructType)
	if !ok || st.Fields == nil {
		return nil
	}
	var names []string
	for _, field := range st.Fields.List {
		for _, name := range field.Names {
			if name.IsExported() {
				names = append(names, typ.Name+"."+name.Name)
			}
		}
	}
	return names
}

func typeSpec(typ *doc.Type) *ast.TypeSpec {
	if typ.Decl == nil {
		return nil
	}
	for _, spec := range typ.Decl.Specs {
		ts, ok := spec.(*ast.TypeSpec)
		if ok && ts.Name != nil && ts.Name.Name == typ.Name {
			return ts
		}
	}
	return nil
}

func goDoc(t *testing.T, args ...string) (string, error) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", append([]string{"doc"}, args...)...)
	cmd.Dir = moduleRoot(t)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func documentsIdentifier(out, name string) bool {
	if strings.Contains(out, "type "+name) {
		return true
	}
	if strings.Contains(out, "StopTimeout() time.Duration") {
		return true
	}
	return strings.Contains(out, "Deprecated")
}

func buildSnippet(t *testing.T, src string) (string, error) {
	t.Helper()
	dir := t.TempDir()
	mod := modulePath(t)
	root := moduleRoot(t)
	replace := root
	if strings.ContainsAny(root, " \t") {
		replace = `"` + root + `"`
	}
	src = strings.ReplaceAll(src, "MOD", mod)
	gomod := "module example.com/aliascheck\n\ngo 1.26\n\nrequire " + mod + " v0.0.0\n\nreplace " + mod + " => " + replace + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "go", "build", "-o", filepath.Join(dir, "aliascheck"), ".")
	cmd.Dir = dir
	cmd.Env = withoutGOFLAGS()
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func modulePath(t *testing.T) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "go", "list", "-m")
	cmd.Dir = moduleRoot(t)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("go list -m: %v\n%s", err, out)
	}
	path := strings.TrimSpace(string(out))
	if path == "" || path == "command-line-arguments" {
		t.Fatalf("go list -m returned %q", path)
	}
	return path
}

func moduleRoot(t *testing.T) string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate test file")
	}
	return filepath.Dir(filepath.Dir(file))
}

func withoutGOFLAGS() []string {
	env := os.Environ()
	out := make([]string, 0, len(env))
	for _, e := range env {
		if strings.HasPrefix(e, "GOFLAGS=") {
			continue
		}
		out = append(out, e)
	}
	return out
}
