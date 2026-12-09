package main

import (
	"bytes"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

func TestQuickstartBuilds(t *testing.T) {
	root := moduleRoot(t)
	// A single main package is written into the working directory.
	// Remove it when this test created it, and refuse to overwrite someone else's file.
	bin := filepath.Join(root, "quickstart")
	if _, err := os.Stat(bin); err == nil {
		t.Fatalf("%s already exists", bin)
	}
	t.Cleanup(func() { _ = os.Remove(bin) })
	out, err := goOutput(t, root, "build", "./examples/...")
	if err != nil {
		t.Fatalf("go build ./examples/...: %v\n%s", err, out)
	}
}

func TestQuickstartPlainMain(t *testing.T) {
	t.Parallel()
	root := moduleRoot(t)
	path := filepath.Join(root, "examples", "quickstart", "main.go")
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(src, []byte("app."+removedName())) {
		t.Fatal("quickstart still names the removed entry point")
	}

	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, src, 0)
	if err != nil {
		t.Fatal(err)
	}
	var hasMain, callsNew, callsRun bool
	ast.Inspect(file, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.FuncDecl:
			if n.Recv == nil && n.Name.Name == "main" {
				hasMain = true
			}
		case *ast.CallExpr:
			sel, ok := n.Fun.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			switch sel.Sel.Name {
			case "New":
				if id, ok := sel.X.(*ast.Ident); ok && id.Name == "app" {
					callsNew = true
				}
			case "Run":
				callsRun = true
			}
		}
		return true
	})
	if !hasMain || !callsNew || !callsRun {
		t.Fatalf("plain main=%v app.New=%v Run=%v", hasMain, callsNew, callsRun)
	}
}

func TestQuickstartConfigErrorExits(t *testing.T) {
	t.Parallel()
	bin := buildQuickstart(t)
	cmd := exec.Command(bin)
	cmd.Env = childEnv("APP_TOKEN_FILE=/nonexistent")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	err := cmd.Run()
	if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 1 {
		t.Fatalf("exit err = %v, code = %v\nstderr:\n%s", err, processExit(cmd), stderr.String())
	}
	if !lineContains(stderr.String(), "exiting", "APP_TOKEN_FILE") {
		t.Fatalf("stderr missing exiting log with APP_TOKEN_FILE:\n%s", stderr.String())
	}
}

func TestQuickstartSignalExitsZero(t *testing.T) {
	t.Parallel()
	bin := buildQuickstart(t)
	cmd := exec.Command(bin)
	cmd.Env = childEnv()
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	logs := newLogBuf("worker running")
	cmd.Stdout = logs
	cmd.Stderr = logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	t.Cleanup(func() {
		if waited || cmd.Process == nil {
			return
		}
		_ = cmd.Process.Kill()
	})

	select {
	case <-logs.hit:
	case <-time.After(5 * time.Second):
		t.Fatalf("did not log worker running:\n%s", logs.String())
	}
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		waited = true
		if err != nil || cmd.ProcessState.ExitCode() != 0 {
			t.Fatalf("exit after SIGTERM: err=%v code=%d\n%s", err, cmd.ProcessState.ExitCode(), logs.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("did not exit within 5s after SIGTERM:\n%s", logs.String())
	}
}

func buildQuickstart(t *testing.T) string {
	t.Helper()
	root := moduleRoot(t)
	bin := filepath.Join(t.TempDir(), "quickstart")
	out, err := goOutput(t, root, "build", "-o", bin, "./examples/quickstart")
	if err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

func childEnv(extra ...string) []string {
	env := []string{"PATH=" + os.Getenv("PATH")}
	return append(env, extra...)
}

func lineContains(text, a, b string) bool {
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, a) && strings.Contains(line, b) {
			return true
		}
	}
	return false
}

func processExit(cmd *exec.Cmd) int {
	if cmd.ProcessState == nil {
		return -1
	}
	return cmd.ProcessState.ExitCode()
}

type logBuf struct {
	mu   sync.Mutex
	buf  bytes.Buffer
	once sync.Once
	hit  chan struct{}
	sub  string
}

func newLogBuf(sub string) *logBuf {
	return &logBuf{hit: make(chan struct{}), sub: sub}
}

func (l *logBuf) Write(p []byte) (int, error) {
	l.mu.Lock()
	n, err := l.buf.Write(p)
	found := strings.Contains(l.buf.String(), l.sub)
	l.mu.Unlock()
	if found {
		l.once.Do(func() { close(l.hit) })
	}
	return n, err
}

func (l *logBuf) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func removedName() string { return "Main" }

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

func goOutput(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	return string(out), err
}
