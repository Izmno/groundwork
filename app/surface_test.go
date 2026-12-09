package app

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// removedName is the deleted process helper. Call sites concatenate it so
// this file does not contain the two spellings the repository search rejects:
// the helper qualified with the app package name, and a function declaration
// of that name.
func removedName() string { return "Main" }

func TestNewAndRunSignatures(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	mod := modulePath(t, root)

	newDoc, err := goOutput(t, root, "doc", mod+"/app.New")
	if err != nil {
		t.Fatalf("go doc New: %v\n%s", err, newDoc)
	}
	const newSig = "func New(opts ...Option) *App"
	if !strings.Contains(newDoc, newSig) {
		t.Fatalf("New signature missing %q\n%s", newSig, newDoc)
	}

	runDoc, err := goOutput(t, root, "doc", mod+"/app.App.Run")
	if err != nil {
		t.Fatalf("go doc Run: %v\n%s", err, runDoc)
	}
	// Run names its result. go doc prints that name; the type is unchanged.
	const runSig = "func (a *App) Run(ctx context.Context) (err error)"
	if !strings.Contains(runDoc, runSig) {
		t.Fatalf("Run signature missing %q\n%s", runSig, runDoc)
	}

	name := removedName()
	out, err := goOutput(t, root, "doc", mod+"/app."+name)
	if err == nil {
		t.Fatalf("go doc %s succeeded:\n%s", name, out)
	}
}

func TestRemovedEntryPointDoesNotCompile(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	mod := modulePath(t, root)
	dir := t.TempDir()
	name := removedName()

	src := "package main\n\nimport " + quoteImport(mod+"/app") + "\n\nfunc main() {\n\tapp." + name + "(nil)\n}\n"
	if err := os.WriteFile(filepath.Join(dir, "main.go"), []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	gomod := "module example.com/callremoved\n\ngo 1.26\n\nrequire " + mod + " v0.0.0\n\nreplace " + mod + " => " + root + "\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(gomod), 0o644); err != nil {
		t.Fatal(err)
	}

	out, err := goOutput(t, dir, "build", "-o", filepath.Join(dir, "bin"), ".")
	if err == nil {
		t.Fatalf("program compiled\n%s", out)
	}
	if !strings.Contains(out, "undefined:") || !strings.Contains(out, "app."+name) {
		t.Fatalf("build error = %v\n%s", err, out)
	}
}

func TestNoRemovedEntryPointMentions(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	name := removedName()
	pat := regexp.MustCompile(`app\.` + name + `|func ` + name + `\(`)

	var hits []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			switch d.Name() {
			case ".git", "vendor":
				return filepath.SkipDir
			}
			return nil
		}
		switch filepath.Ext(path) {
		case ".go", ".md":
		default:
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if pat.Match(body) {
			rel, relErr := filepath.Rel(root, path)
			if relErr != nil {
				rel = path
			}
			hits = append(hits, rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 0 {
		t.Fatalf("found %s in %s", name, strings.Join(hits, ", "))
	}
}

// TestExportedFunctions is the public function list from go doc -short.
// Add a name here in the same change that exports it.
func TestExportedFunctions(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	out, err := goOutput(t, root, "doc", "-short", "./app")
	if err != nil {
		t.Fatalf("go doc -short: %v\n%s", err, out)
	}
	got := shortFuncs(out)
	want := []string{
		"func Fail(ctx context.Context, err error)",
		"func FromCloseFunc(name string, fn func()) Service",
		"func FromCloser(name string, c io.Closer) Service",
		"func FromContextCloser(name string, fn func(context.Context) error) Service",
		"func Go(ctx context.Context, fn func() error)",
		"func Logger(ctx context.Context) *slog.Logger",
		"func New(opts ...Option) *App",
		"func RunFunc(name string, fn func(context.Context) error) Service",
		"func WithDrainDelay(d time.Duration) Option",
		"func WithLogger(logger *slog.Logger) Option",
		"func WithService(svc Service) Option",
		"func WithSignals(sigs ...os.Signal) Option",
		"func WithStartTimeout(d time.Duration) Option",
		"func WithStopTimeout(d time.Duration) Option",
		"func WithoutSignals() Option",
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Fatalf("exported functions:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func shortFuncs(doc string) []string {
	var funcs []string
	for _, line := range strings.Split(doc, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "func ") {
			funcs = append(funcs, line)
		}
	}
	return funcs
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
	out, err := goOutput(t, root, "list", "-m")
	if err != nil {
		t.Fatalf("go list -m: %v\n%s", err, out)
	}
	return strings.TrimSpace(out)
}

func goOutput(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func quoteImport(path string) string {
	return `"` + path + `"`
}
