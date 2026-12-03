package conf

import (
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestFieldErrorNilAndText(t *testing.T) {
	t.Parallel()
	if err := FieldError("BatchSize", nil); err != nil {
		t.Fatalf("nil err = %v", err)
	}
	sentinel := errors.New("too big")
	err := FieldError("BatchSize", sentinel)
	if err.Error() != "too big" {
		t.Fatalf("Error() = %q", err.Error())
	}
	if !errors.Is(err, sentinel) {
		t.Fatal("errors.Is missed the wrapped error")
	}
	got := FieldErrorf("BatchSize", "batch size %d is outside 1..%d", 5000, 1000)
	if got.Error() != "batch size 5000 is outside 1..1000" {
		t.Fatalf("FieldErrorf = %q", got.Error())
	}
}

// fieldRelay is loaded once as RELAY_* and once as LEDGER_RELAY_*.
// Validate names the Go field, not the variable.
type fieldRelay struct {
	BatchSize    int           `default:"100"`
	PollInterval time.Duration `default:"1s"`
}

func (r fieldRelay) Validate() error {
	var errs []error
	if r.BatchSize > 1000 {
		errs = append(errs, FieldErrorf("BatchSize", "batch size %d is outside 1..1000", r.BatchSize))
	}
	if r.PollInterval < 10*time.Millisecond {
		errs = append(errs, FieldError("PollInterval", errFieldPoll))
	}
	return errors.Join(errs...)
}

var errFieldPoll = errors.New("poll out of range")

func TestFieldErrorFollowsThePrefix(t *testing.T) {
	t.Parallel()
	for _, prefix := range []string{"RELAY", "LEDGER_RELAY"} {
		t.Run(prefix, func(t *testing.T) {
			t.Parallel()
			_, err := Load[fieldRelay](Prefix(prefix), FromMap(map[string]string{
				prefix + "_BATCH_SIZE":    "5000",
				prefix + "_POLL_INTERVAL": "1ms",
			}))
			want := strings.Join([]string{
				"conf: 2 problems",
				"  - " + prefix + "_BATCH_SIZE (BatchSize): batch size 5000 is outside 1..1000",
				"  - " + prefix + "_POLL_INTERVAL (PollInterval): poll out of range",
			}, "\n")
			if err == nil || err.Error() != want {
				t.Fatalf("error =\n%v\nwant\n%s", err, want)
			}
			if !errors.Is(err, errFieldPoll) {
				t.Fatalf("sentinel dropped: %v", err)
			}
			ps := Problems(err)
			if len(ps) != 2 || ps[0].Op != OpValidate || ps[0].Value != "" || ps[1].Env != prefix+"_POLL_INTERVAL" {
				t.Fatalf("problems = %#v", ps)
			}
		})
	}
}

type fieldHost struct {
	Relay fieldRelay
}

func TestFieldErrorNamesTheNestedVariable(t *testing.T) {
	t.Parallel()
	cfg, err := Load[fieldHost](Prefix("LEDGER"), FromMap(map[string]string{
		"LEDGER_RELAY_BATCH_SIZE": "5000",
	}))
	if cfg.Relay.BatchSize != 5000 {
		t.Fatalf("decoded = %+v", cfg)
	}
	want := "conf: 1 problem\n  - LEDGER_RELAY_BATCH_SIZE (Relay.BatchSize): batch size 5000 is outside 1..1000"
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

type countedRelay struct {
	BatchSize int
	Poll      int
	Broker    string `conf:"required"`
}

func (r countedRelay) Validate() error {
	var errs []error
	if r.BatchSize > 1000 {
		errs = append(errs, FieldError("BatchSize", errors.New("batch size 5000 is outside 1..1000")))
	}
	if r.Poll > 0 && r.Poll < 10 {
		errs = append(errs, FieldError("Poll", errors.New("poll interval 1ms is below 10ms")))
	}
	return errors.Join(errs...)
}

func TestFieldErrorJoinsWithOtherProblems(t *testing.T) {
	t.Parallel()
	_, err := Load[countedRelay](Prefix("RELAY"), FromMap(map[string]string{
		"RELAY_BATCH_SIZE": "5000",
		"RELAY_POLL":       "1",
	}))
	want := strings.Join([]string{
		"conf: 3 problems",
		"  - RELAY_BROKER (Broker): required variable is not set",
		"  - RELAY_BATCH_SIZE (BatchSize): batch size 5000 is outside 1..1000",
		"  - RELAY_POLL (Poll): poll interval 1ms is below 10ms",
	}, "\n")
	if err == nil || err.Error() != want {
		t.Fatalf("error =\n%v\nwant\n%s", err, want)
	}
}

type renamedField struct {
	BatchSize int `env:"BATCH"`
}

func (renamedField) Validate() error {
	return FieldError("BatchSize", errors.New("too big"))
}

type absoluteField struct {
	BatchSize int `env:"/BATCH_SIZE"`
}

func (absoluteField) Validate() error {
	return FieldError("BatchSize", errors.New("too big"))
}

type parentDB struct {
	DB struct {
		URL string
	}
}

func (p parentDB) Validate() error {
	if p.DB.URL == "bad" {
		return FieldError("DB.URL", errors.New("bad url"))
	}
	return nil
}

type urlBox struct {
	URL string
}

type parentPtr struct {
	DB *urlBox
}

func (p parentPtr) Validate() error {
	if p.DB != nil && p.DB.URL == "bad" {
		return FieldError("DB.URL", errors.New("bad url"))
	}
	return nil
}

type inlineNamed struct {
	Relay fieldRelay `env:",inline"`
}

type onlySize struct {
	BatchSize int
}

type promotedSize struct {
	onlySize
}

func (p promotedSize) Validate() error {
	if p.BatchSize > 10 {
		return FieldError("BatchSize", errors.New("too big"))
	}
	return nil
}

func TestFieldErrorResolvesNames(t *testing.T) {
	t.Parallel()

	t.Run("renamed segment", func(t *testing.T) {
		t.Parallel()
		_, err := Load[renamedField](Prefix("APP"), FromMap(map[string]string{"APP_BATCH": "9"}))
		want := "conf: 1 problem\n  - APP_BATCH (BatchSize): too big"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("absolute name ignores the prefix", func(t *testing.T) {
		t.Parallel()
		_, err := Load[absoluteField](Prefix("APP"), FromMap(map[string]string{"BATCH_SIZE": "9"}))
		want := "conf: 1 problem\n  - BATCH_SIZE (BatchSize): too big"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("dot path", func(t *testing.T) {
		t.Parallel()
		_, err := Load[parentDB](FromMap(map[string]string{"DB_URL": "bad"}))
		want := "conf: 1 problem\n  - DB_URL (DB.URL): bad url"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("pointer path", func(t *testing.T) {
		t.Parallel()
		_, err := Load[parentPtr](FromMap(map[string]string{"DB_URL": "bad"}))
		want := "conf: 1 problem\n  - DB_URL (DB.URL): bad url"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("inline field keeps the parent name out of the variable", func(t *testing.T) {
		t.Parallel()
		_, err := Load[inlineNamed](FromMap(map[string]string{"BATCH_SIZE": "5000"}))
		want := "conf: 1 problem\n  - BATCH_SIZE (Relay.BatchSize): batch size 5000 is outside 1..1000"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("promoted field", func(t *testing.T) {
		t.Parallel()
		_, err := Load[promotedSize](FromMap(map[string]string{"BATCH_SIZE": "50"}))
		want := "conf: 1 problem\n  - BATCH_SIZE (BatchSize): too big"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})
}

type unknownField struct {
	BatchSize int
}

func (unknownField) Validate() error {
	return FieldError("BatchSz", errors.New("too big"))
}

type emptyFieldName struct {
	N int
}

func (emptyFieldName) Validate() error {
	return FieldError("  ", errors.New("too big"))
}

type nameA struct {
	Name string `env:"A_NAME"`
}

type nameB struct {
	Name string `env:"B_NAME"`
}

type bothNames struct {
	nameA
	nameB
}

func (bothNames) Validate() error {
	return FieldError("Name", errors.New("which"))
}

type bothNamed struct {
	nameA
	nameB
}

func (bothNamed) Validate() error {
	return errors.Join(
		FieldError("nameA.Name", errors.New("bad a")),
		FieldError("nameB.Name", errors.New("bad b")),
	)
}

type skippedField struct {
	Hidden string `env:"-"`
	Shown  string
}

func (skippedField) Validate() error {
	return FieldError("Hidden", errors.New("nope"))
}

func TestFieldErrorBadNames(t *testing.T) {
	t.Parallel()

	t.Run("unknown", func(t *testing.T) {
		t.Parallel()
		_, err := Load[unknownField](Prefix("RELAY"), FromMap(nil))
		want := "conf: 1 problem\n  - RELAY (unknownField): unknown field \"BatchSz\": too big"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("empty", func(t *testing.T) {
		t.Parallel()
		_, err := Load[emptyFieldName](FromMap(nil))
		want := "conf: 1 problem\n  - emptyFieldName: empty field name: too big"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("ambiguous promoted name", func(t *testing.T) {
		t.Parallel()
		_, err := Load[bothNames](FromMap(nil))
		want := "conf: 1 problem\n  - bothNames: field \"Name\" matches nameA.Name, nameB.Name: which"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("explicit path when the short name is ambiguous", func(t *testing.T) {
		t.Parallel()
		_, err := Load[bothNamed](FromMap(nil))
		want := strings.Join([]string{
			"conf: 2 problems",
			"  - A_NAME (Name): bad a",
			"  - B_NAME (Name): bad b",
		}, "\n")
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})

	t.Run("skipped field", func(t *testing.T) {
		t.Parallel()
		_, err := Load[skippedField](FromMap(nil))
		want := "conf: 1 problem\n  - skippedField: unknown field \"Hidden\": nope"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})
}

var errFieldLimit = errors.New("over the limit")

type wrappedField struct {
	N int
}

func (wrappedField) Validate() error {
	return fmt.Errorf("limits: %w", FieldError("N", errFieldLimit))
}

type codedField struct{ n int }

func (e *codedField) Error() string { return "coded" }

type asField struct {
	N int
}

func (asField) Validate() error {
	return FieldError("N", &codedField{n: 4})
}

type nilFieldErr struct {
	N int
}

func (nilFieldErr) Validate() error { return FieldError("N", nil) }

type fieldHoldsJoin struct {
	N int
}

func (fieldHoldsJoin) Validate() error {
	return FieldError("N", errors.Join(errors.New("low"), errors.New("high")))
}

func TestFieldErrorKeepsIsAndAs(t *testing.T) {
	t.Parallel()

	t.Run("wrapper", func(t *testing.T) {
		t.Parallel()
		_, err := Load[wrappedField](FromMap(map[string]string{"N": "1"}))
		want := "conf: 1 problem\n  - N (N): limits: over the limit"
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
		if !errors.Is(err, errFieldLimit) {
			t.Fatalf("sentinel dropped: %v", err)
		}
	})

	t.Run("errors.As", func(t *testing.T) {
		t.Parallel()
		_, err := Load[asField](FromMap(nil))
		var got *codedField
		if !errors.As(err, &got) || got == nil || got.n != 4 {
			t.Fatalf("errors.As = %#v, err = %v", got, err)
		}
	})

	t.Run("nil field error", func(t *testing.T) {
		t.Parallel()
		if _, err := Load[nilFieldErr](FromMap(nil)); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("field error wrapping a join", func(t *testing.T) {
		t.Parallel()
		_, err := Load[fieldHoldsJoin](FromMap(nil))
		want := strings.Join([]string{
			"conf: 2 problems",
			"  - N (N): low",
			"  - N (N): high",
		}, "\n")
		if err == nil || err.Error() != want {
			t.Fatalf("error =\n%v\nwant\n%s", err, want)
		}
	})
}

type secretNamed struct {
	Token string `conf:"secret"`
}

func (secretNamed) Validate() error {
	return FieldError("Token", errors.New("token rejected"))
}

var errTokenRejected = errors.New("token rejected")

type leakyToken struct {
	Token string `conf:"secret"`
	Batch int
}

func (s leakyToken) Validate() error {
	return errors.Join(
		FieldError("Token", fmt.Errorf("%w: %s", errTokenRejected, s.Token)),
		FieldErrorf("Batch", "batch %d", s.Batch),
	)
}

type leakyPlain struct {
	Token string `conf:"secret"`
}

func (s leakyPlain) Validate() error {
	return errors.New("bad " + s.Token)
}

type prefixSecret struct {
	Token string `conf:"secret"`
	Extra string `conf:"secret"`
}

func (s prefixSecret) Validate() error {
	return errors.New("saw " + s.Extra)
}

type ptrSecret struct {
	Token *string `conf:"secret"`
}

func (s ptrSecret) Validate() error {
	if s.Token == nil {
		return errors.New("missing token")
	}
	return FieldError("Token", errors.New("rejected "+*s.Token))
}

func TestValidateHidesSecretStrings(t *testing.T) {
	t.Parallel()
	const token = "super-secret-token-value"
	const longer = "super-secret-token-value-extra"

	t.Run("field error and a sibling", func(t *testing.T) {
		t.Parallel()
		_, err := Load[leakyToken](FromMap(map[string]string{
			"TOKEN": token,
			"BATCH": "5",
		}))
		want := strings.Join([]string{
			"conf: 2 problems",
			"  - TOKEN (Token): token rejected: " + SecretMask,
			"  - BATCH (Batch): batch 5",
		}, "\n")
		if err == nil || err.Error() != want {
			t.Fatal("masked load error did not match")
		}
		if strings.Contains(err.Error(), token) {
			t.Fatal("secret leaked in the load error")
		}
		if !errors.Is(err, errTokenRejected) {
			t.Fatal("sentinel was dropped while masking")
		}
		ps := Problems(err)
		if len(ps) != 2 || !ps[0].Secret || ps[0].Value != "" {
			t.Fatal("secret problem was not marked")
		}
		if ps[0].Err == nil || strings.Contains(ps[0].Err.Error(), token) {
			t.Fatal("problem error text still contains the secret")
		}
		if ps[1].Msg != "batch 5" || ps[1].Secret {
			t.Fatal("non-secret problem was rewritten")
		}
	})

	t.Run("plain error", func(t *testing.T) {
		t.Parallel()
		_, err := Load[leakyPlain](FromMap(map[string]string{"TOKEN": token}))
		want := "conf: 1 problem\n  - leakyPlain: bad " + SecretMask
		if err == nil || err.Error() != want || strings.Contains(err.Error(), token) {
			t.Fatal("plain Validate error leaked the secret")
		}
	})

	t.Run("longer secret is masked before a prefix of it", func(t *testing.T) {
		t.Parallel()
		_, err := Load[prefixSecret](FromMap(map[string]string{
			"TOKEN": token,
			"EXTRA": longer,
		}))
		if err == nil || strings.Contains(err.Error(), token) || strings.Contains(err.Error(), longer) {
			t.Fatal("a secret prefix survived masking")
		}
		want := "conf: 1 problem\n  - prefixSecret: saw " + SecretMask
		if err.Error() != want {
			t.Fatal("longer secret was not masked whole")
		}
	})

	t.Run("pointer string", func(t *testing.T) {
		t.Parallel()
		_, err := Load[ptrSecret](FromMap(map[string]string{"TOKEN": token}))
		want := "conf: 1 problem\n  - TOKEN (Token): rejected " + SecretMask
		if err == nil || err.Error() != want || strings.Contains(err.Error(), token) {
			t.Fatal("pointer secret leaked")
		}
	})
}

func TestFieldErrorMarksSecretProblems(t *testing.T) {
	t.Parallel()
	const token = "super-secret-token-value"
	_, err := Load[secretNamed](FromMap(map[string]string{"TOKEN": token}))
	if err == nil || strings.Contains(err.Error(), token) {
		t.Fatal("secret leaked or Validate did not fail")
	}
	ps := Problems(err)
	if len(ps) != 1 || !ps[0].Secret || ps[0].Value != "" || ps[0].Env != "TOKEN" || ps[0].Msg != "token rejected" {
		t.Fatalf("problem = %#v", ps)
	}
}
