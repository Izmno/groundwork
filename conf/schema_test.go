package conf

import (
	"reflect"
	"testing"
)

type declValue struct{ N int }

func (declValue) Validate() error { return nil }

type declPtr struct{ N int }

func (*declPtr) Validate() error { return nil }

type declEmbed struct{ declValue }

type declNested struct{ declEmbed }

type declOwn struct{ declValue }

func (declOwn) Validate() error { return nil }

type declOwnPtr struct{ declValue }

func (*declOwnPtr) Validate() error { return nil }

type declBox[T any] struct{ V T }

func (declBox[T]) Validate() error { return nil }

type declWrap[T any] struct{ declBox[T] }

type declIface struct{ validatorIface }

type validatorIface interface{ Validate() error }

type declPort int

func (declPort) Validate() error { return nil }

type declPlain struct{ N int }

type declA struct{ N int }

func (declA) Validate() error { return nil }

type declB struct{ N int }

func (declB) Validate() error { return nil }

type declBoth struct {
	declA
	declB
}

func TestDeclaresValidator(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		typ  reflect.Type
		want bool
	}{
		{"value", reflect.TypeOf(declValue{}), true},
		{"pointer value", reflect.TypeOf(&declValue{}), true},
		{"pointer receiver", reflect.TypeOf(declPtr{}), true},
		{"pointer to pointer receiver", reflect.TypeOf(&declPtr{}), true},
		{"promoted", reflect.TypeOf(declEmbed{}), false},
		{"promoted pointer", reflect.TypeOf(&declEmbed{}), false},
		{"nested promotion", reflect.TypeOf(declNested{}), false},
		{"shadows with value method", reflect.TypeOf(declOwn{}), true},
		{"shadows with pointer method", reflect.TypeOf(declOwnPtr{}), true},
		{"generic declared", reflect.TypeOf(declBox[int]{}), true},
		{"generic promoted", reflect.TypeOf(declWrap[int]{}), false},
		{"embedded interface", reflect.TypeOf(declIface{}), false},
		{"interface", reflect.TypeOf((*validatorIface)(nil)).Elem(), true},
		{"non-struct", reflect.TypeOf(declPort(0)), true},
		{"no method", reflect.TypeOf(declPlain{}), false},
		{"ambiguous embed", reflect.TypeOf(declBoth{}), false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := declaresValidator(tc.typ); got != tc.want {
				t.Fatalf("declaresValidator(%s) = %v, want %v", tc.typ, got, tc.want)
			}
		})
	}
}
