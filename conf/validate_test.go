package conf_test

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Izmno/groundwork/conf"
)

// promotedCall counts Validate calls. The counter sits on the struct that
// declares the method, so a promoted call and a direct call share it.
type promotedCall struct {
	calls *int
}

func (p promotedCall) hit() {
	if p.calls != nil {
		*p.calls++
	}
}

func newCalls() (*int, promotedCall) {
	n := 0
	return &n, promotedCall{calls: &n}
}

// PromRelay is exported so package conf can call Validate on the embedded
// field. An unexported field is not callable from conf, and only the promoted
// method on the root runs.
type PromRelay struct {
	promotedCall
	BatchSize int `default:"100"`
}

func (r PromRelay) Validate() error {
	r.hit()
	if r.BatchSize > 1000 {
		return errors.New("batch size too large")
	}
	return nil
}

type promRelayConfig struct {
	PromRelay `env:",inline"`
}

type PromPtrRelay struct {
	promotedCall
	BatchSize int
}

func (r *PromPtrRelay) Validate() error {
	r.hit()
	if r.BatchSize > 1000 {
		return errors.New("pointer batch too large")
	}
	return nil
}

type promPtrConfig struct {
	PromPtrRelay
}

type PromInner struct {
	promotedCall
	N int
}

func (p PromInner) Validate() error {
	p.hit()
	if p.N > 5 {
		return errors.New("inner too big")
	}
	return nil
}

type PromMid struct {
	PromInner
}

type promTop struct {
	PromMid `env:",inline"`
}

type PromMidOwn struct {
	promotedCall
	PromInner
}

func (p PromMidOwn) Validate() error {
	p.hit()
	if p.N > 5 {
		return errors.New("mid too big")
	}
	return nil
}

type promTopOwn struct {
	PromMidOwn
}

type promOuter struct {
	promotedCall
	PromRelay
	Mode string
}

func (p promOuter) Validate() error {
	p.hit()
	if p.Mode == "bad" {
		return errors.New("bad mode")
	}
	return nil
}

type promOuterPtr struct {
	promotedCall
	PromRelay
}

func (p *promOuterPtr) Validate() error {
	p.hit()
	return errors.New("outer pointer")
}

type promNamed struct {
	Relay PromRelay `env:",inline"`
}

type PromJoined struct {
	N int
}

func (p PromJoined) Validate() error {
	return &conf.Error{Problems: []conf.Problem{
		{Op: conf.OpValidate, Path: "N", Msg: "too low"},
		{Op: conf.OpValidate, Path: "N", Msg: "too high"},
	}}
}

type promJoinedConfig struct {
	PromJoined
}

// pvSecret is unexported. Package conf cannot call its method through the
// field, only through a promoted method on an exported parent.
type pvSecret struct {
	promotedCall
	N int
}

func (p pvSecret) Validate() error {
	p.hit()
	if p.N > 1 {
		return errors.New("secret too big")
	}
	return nil
}

// PromShell is the nearest exported value. pvSecret stays unexported, so
// conf calls the method promoted onto PromShell.
type PromShell struct {
	pvSecret
}

type promShellConfig struct {
	PromShell
}

type promHiddenConfig struct {
	pvSecret
}

type PromNil struct {
	promotedCall
	N int
}

func (p *PromNil) Validate() error {
	p.hit()
	if p.N == 0 {
		return errors.New("need n")
	}
	return nil
}

type promNilConfig struct {
	*PromNil
}

type promTextBody struct {
	n int
}

func (p promTextBody) Validate() error {
	if p.n > 10 {
		return errors.New("text too big")
	}
	return nil
}

type PromText struct {
	promTextBody
}

func (p *PromText) UnmarshalText(b []byte) error {
	n, err := strconv.Atoi(string(b))
	if err != nil {
		return err
	}
	p.n = n
	return nil
}

type promTextConfig struct {
	PromText `env:"ITEM"`
}

type PromPort int

func (p PromPort) Validate() error {
	if p < 1 || p > 10 {
		return errors.New("port out of range")
	}
	return nil
}

type promPortConfig struct {
	Port PromPort
}

type PromBox[T any] struct {
	promotedCall
	V T
}

func (b PromBox[T]) Validate() error {
	b.hit()
	return errors.New("box")
}

type promBoxConfig struct {
	PromBox[int]
}

type PromSideA struct {
	promotedCall
	A int
}

func (p PromSideA) Validate() error {
	p.hit()
	if p.A > 1 {
		return errors.New("from a")
	}
	return nil
}

type PromSideB struct {
	promotedCall
	B int
}

func (p PromSideB) Validate() error {
	p.hit()
	if p.B > 1 {
		return errors.New("from b")
	}
	return nil
}

type promAmbiguous struct {
	PromSideA
	PromSideB
}

func TestPromotedValidateRunsOnce(t *testing.T) {
	t.Parallel()

	t.Run("root embed", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promRelayConfig{PromRelay: PromRelay{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"BATCH_SIZE": "5000"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "PromRelay: batch size too large")
		if cfg.BatchSize != 5000 {
			t.Fatalf("decoded batch = %d", cfg.BatchSize)
		}
	})

	t.Run("root embed succeeds", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promRelayConfig{PromRelay: PromRelay{promotedCall: mark}}
		if err := conf.LoadInto(&cfg, conf.FromMap(nil)); err != nil {
			t.Fatal(err)
		}
		if cfg.BatchSize != 100 {
			t.Fatalf("default = %d", cfg.BatchSize)
		}
		assertCalls(t, *n, 1)
	})

	t.Run("pointer receiver", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promPtrConfig{PromPtrRelay: PromPtrRelay{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"BATCH_SIZE": "5000"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "PromPtrRelay: pointer batch too large")
	})

	t.Run("nested inline", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promTop{PromMid: PromMid{PromInner: PromInner{promotedCall: mark}}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"N": "9"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "PromInner: inner too big")
	})

	t.Run("nested own method", func(t *testing.T) {
		t.Parallel()
		innerN, innerMark := newCalls()
		midN, midMark := newCalls()
		cfg := promTopOwn{PromMidOwn: PromMidOwn{
			promotedCall: midMark,
			PromInner:    PromInner{promotedCall: innerMark},
		}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"N": "9"}))
		assertCalls(t, *innerN, 1)
		assertCalls(t, *midN, 1)
		assertProblems(t, err, "PromInner: inner too big", "PromMidOwn: mid too big")
	})

	t.Run("outer method shadows", func(t *testing.T) {
		t.Parallel()
		relayN, relayMark := newCalls()
		outerN, outerMark := newCalls()
		cfg := promOuter{
			promotedCall: outerMark,
			PromRelay:    PromRelay{promotedCall: relayMark},
		}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{
			"BATCH_SIZE": "5000",
			"MODE":       "bad",
		}))
		assertCalls(t, *relayN, 1)
		assertCalls(t, *outerN, 1)
		assertProblems(t, err, "PromRelay: batch size too large", "promOuter: bad mode")
	})

	t.Run("outer pointer method shadows", func(t *testing.T) {
		t.Parallel()
		relayN, relayMark := newCalls()
		outerN, outerMark := newCalls()
		cfg := promOuterPtr{
			promotedCall: outerMark,
			PromRelay:    PromRelay{promotedCall: relayMark},
		}
		err := conf.LoadInto(&cfg, conf.FromMap(nil))
		assertCalls(t, *relayN, 1)
		assertCalls(t, *outerN, 1)
		assertProblems(t, err, "promOuterPtr: outer pointer")
	})

	t.Run("named inline is not promoted", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promNamed{Relay: PromRelay{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"BATCH_SIZE": "5000"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "Relay: batch size too large")
	})

	t.Run("joined problems are not doubled", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[promJoinedConfig](conf.FromMap(nil))
		assertProblems(t, err, "N: too low", "N: too high")
	})

	t.Run("unexported source uses the exported shell", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promShellConfig{PromShell: PromShell{pvSecret: pvSecret{promotedCall: mark}}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"N": "4"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "PromShell: secret too big")
	})

	t.Run("unexported embed on the root still runs", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promHiddenConfig{pvSecret: pvSecret{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"N": "4"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "promHiddenConfig: secret too big")
	})

	t.Run("nil embedded pointer is skipped", func(t *testing.T) {
		t.Parallel()
		if _, err := conf.Load[promNilConfig](conf.FromMap(nil)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("set embedded pointer", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promNilConfig{PromNil: &PromNil{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"N": "0"}))
		assertCalls(t, *n, 1)
		assertProblems(t, err, "PromNil: need n")
	})

	t.Run("text leaf keeps a promoted method", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[promTextConfig](conf.FromMap(map[string]string{"ITEM": "50"}))
		assertProblems(t, err, "PromText: text too big")
	})

	t.Run("non-struct value", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[promPortConfig](conf.FromMap(map[string]string{"PORT": "80"}))
		assertProblems(t, err, "Port: port out of range")
	})

	t.Run("generic embed", func(t *testing.T) {
		t.Parallel()
		n, mark := newCalls()
		cfg := promBoxConfig{PromBox: PromBox[int]{promotedCall: mark}}
		err := conf.LoadInto(&cfg, conf.FromMap(nil))
		assertCalls(t, *n, 1)
		ps := conf.Problems(err)
		if len(ps) != 1 || ps[0].Msg != "box" {
			t.Fatalf("problems = %#v\n%v", ps, err)
		}
	})

	t.Run("ambiguous embeds both run", func(t *testing.T) {
		t.Parallel()
		aN, aMark := newCalls()
		bN, bMark := newCalls()
		cfg := promAmbiguous{
			PromSideA: PromSideA{promotedCall: aMark},
			PromSideB: PromSideB{promotedCall: bMark},
		}
		err := conf.LoadInto(&cfg, conf.FromMap(map[string]string{"A": "2", "B": "3"}))
		assertCalls(t, *aN, 1)
		assertCalls(t, *bN, 1)
		assertProblems(t, err, "PromSideA: from a", "PromSideB: from b")
	})
}

func ExampleLoad_embeddedValidate() {
	cfg, err := conf.Load[batchConfig](conf.FromMap(map[string]string{
		"BATCH_SIZE": "5000",
	}))
	fmt.Println(cfg.BatchSize)
	fmt.Println(err)
	// Output:
	// 5000
	// conf: 1 problem
	//   - BatchRelay: batch size too large
}

type BatchRelay struct {
	BatchSize int `default:"100"`
}

func (r BatchRelay) Validate() error {
	if r.BatchSize > 1000 {
		return errors.New("batch size too large")
	}
	return nil
}

type batchConfig struct {
	BatchRelay `env:",inline"`
}

func assertCalls(t *testing.T, got, want int) {
	t.Helper()
	if got != want {
		t.Fatalf("Validate calls = %d, want %d", got, want)
	}
}

func assertProblems(t *testing.T, err error, want ...string) {
	t.Helper()
	ps := conf.Problems(err)
	got := make([]string, len(ps))
	for i, p := range ps {
		got[i] = p.Path + ": " + p.Msg
	}
	if len(got) != len(want) {
		t.Fatalf("problems = %q, want %q\n%v", got, want, err)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("problems = %q, want %q\n%v", got, want, err)
		}
	}
}

// errJoinBatch and errJoinPoll are the two checks a Validate method joined
// into one return. Load used to keep that join as a single problem, so the
// header undercounted and the second check had no "  - " bullet.
var (
	errJoinBatch = errors.New("batch size 5000 is outside 1..1000")
	errJoinPoll  = errors.New("poll interval 1ms is below 10ms")
)

// joinRelay returns both checks and leaves a required variable unset.
// The load error has to name all three, in one list.
type joinRelay struct {
	BatchSize    int           `default:"100"`
	PollInterval time.Duration `default:"1s"`
	Broker       string        `conf:"required"`
}

func (r joinRelay) Validate() error {
	var errs []error
	if r.BatchSize > 1000 {
		errs = append(errs, errJoinBatch)
	}
	if r.PollInterval < 10*time.Millisecond {
		errs = append(errs, errJoinPoll)
	}
	return errors.Join(errs...)
}

func TestValidateJoinIsSeparateProblems(t *testing.T) {
	t.Parallel()
	cfg, err := conf.Load[joinRelay](conf.Prefix("RELAY"), conf.FromMap(map[string]string{
		"RELAY_BATCH_SIZE":    "5000",
		"RELAY_POLL_INTERVAL": "1ms",
	}))
	if cfg.BatchSize != 5000 || cfg.PollInterval != time.Millisecond {
		t.Fatalf("decoded cfg = %+v", cfg)
	}
	want := strings.Join([]string{
		"conf: 3 problems",
		"  - RELAY_BROKER (Broker): required variable is not set",
		"  - RELAY (joinRelay): batch size 5000 is outside 1..1000",
		"  - RELAY (joinRelay): poll interval 1ms is below 10ms",
	}, "\n")
	assertErrorText(t, err, want)
	if !errors.Is(err, errJoinBatch) || !errors.Is(err, errJoinPoll) {
		t.Fatalf("joined sentinels were dropped: %v", err)
	}
	for _, p := range conf.Problems(err) {
		if strings.Contains(p.Msg, "\n") {
			t.Fatalf("problem message still spans lines: %q", p.Msg)
		}
	}
}

type wrapJoin struct {
	N int
}

func (wrapJoin) Validate() error {
	return fmt.Errorf("limits: %w", errors.Join(errors.New("low"), errors.New("high")))
}

type mixJoin struct{}

func (mixJoin) Validate() error {
	return errors.Join(
		&conf.Error{Problems: []conf.Problem{
			{Op: conf.OpValidate, Env: "A", Path: "A", Msg: "low"},
		}},
		errors.New("plain"),
	)
}

type wrappedConf struct{}

func (wrappedConf) Validate() error {
	return fmt.Errorf("check: %w", &conf.Error{Problems: []conf.Problem{
		{Op: conf.OpValidate, Env: "A", Path: "N", Msg: "low"},
	}})
}

type nilConfErr struct{}

func (nilConfErr) Validate() error { return (*conf.Error)(nil) }

var errSparseKept = errors.New("kept")

type sparseJoin struct{}

func (sparseJoin) Error() string { return "sparse" }

func (sparseJoin) Unwrap() []error { return []error{nil, errSparseKept} }

type sparseCfg struct{}

func (sparseCfg) Validate() error { return sparseJoin{} }

type emptyJoin struct{}

func (emptyJoin) Error() string { return "empty join" }

func (emptyJoin) Unwrap() []error { return nil }

type emptyJoinCfg struct{}

func (emptyJoinCfg) Validate() error { return emptyJoin{} }

type codeError struct{ code int }

func (e *codeError) Error() string { return "coded" }

type codeCfg struct{}

func (codeCfg) Validate() error {
	return errors.Join(&codeError{code: 7}, errors.New("other"))
}

func TestValidateJoinShapes(t *testing.T) {
	t.Parallel()

	t.Run("wrapper around a join", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[wrapJoin](conf.FromMap(map[string]string{"N": "1"}))
		assertErrorText(t, err, strings.Join([]string{
			"conf: 2 problems",
			"  - wrapJoin: low",
			"  - wrapJoin: high",
		}, "\n"))
	})

	t.Run("join keeps a conf error and a plain error", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[mixJoin](conf.FromMap(nil))
		assertErrorText(t, err, strings.Join([]string{
			"conf: 2 problems",
			"  - A (A): low",
			"  - mixJoin: plain",
		}, "\n"))
		ps := conf.Problems(err)
		if len(ps) != 2 || ps[0].Op != conf.OpValidate || ps[0].Env != "A" || ps[1].Msg != "plain" {
			t.Fatalf("problems = %#v", ps)
		}
	})

	t.Run("wrapped conf error is copied", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[wrappedConf](conf.FromMap(nil))
		assertErrorText(t, err, "conf: 1 problem\n  - A (N): low")
		ps := conf.Problems(err)
		if len(ps) != 1 || ps[0].Path != "N" || ps[0].Msg != "low" {
			t.Fatalf("problems = %#v", ps)
		}
	})

	t.Run("nil conf error", func(t *testing.T) {
		t.Parallel()
		if _, err := conf.Load[nilConfErr](conf.FromMap(nil)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("nil join element is skipped", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[sparseCfg](conf.FromMap(nil))
		assertErrorText(t, err, "conf: 1 problem\n  - sparseCfg: kept")
		if !errors.Is(err, errSparseKept) {
			t.Fatalf("sentinel dropped: %v", err)
		}
	})

	t.Run("empty join is kept", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[emptyJoinCfg](conf.FromMap(nil))
		assertErrorText(t, err, "conf: 1 problem\n  - emptyJoinCfg: empty join")
	})

	t.Run("errors.As sees a joined type", func(t *testing.T) {
		t.Parallel()
		_, err := conf.Load[codeCfg](conf.FromMap(nil))
		var got *codeError
		if !errors.As(err, &got) || got == nil || got.code != 7 {
			t.Fatalf("errors.As = %v, err = %v", got, err)
		}
	})
}

func assertErrorText(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}
