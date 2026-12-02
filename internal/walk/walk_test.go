package walk

import (
	"reflect"
	"testing"
)

type inner struct {
	Port int
}

type outer struct {
	Name   string
	Child  *inner
	Direct inner
}

func TestSetAllocatesPointers(t *testing.T) {
	t.Parallel()
	o := &outer{}
	root := reflect.ValueOf(o).Elem()
	// Child is field 1, Port is field 0 of inner.
	if err := Set(root, []int{1, 0}, reflect.ValueOf(8080)); err != nil {
		t.Fatal(err)
	}
	if o.Child == nil || o.Child.Port != 8080 {
		t.Fatalf("pointer child = %#v", o.Child)
	}
	got, ok := Lookup(root, []int{1, 0})
	if !ok || got.Int() != 8080 {
		t.Fatalf("lookup = %v ok=%v", got, ok)
	}
	if _, ok := Lookup(root, []int{1, 3}); ok {
		t.Fatal("out of range index was found")
	}
}

func TestEnsureAllocatesWithoutSetting(t *testing.T) {
	t.Parallel()
	o := &outer{Name: "kept"}
	root := reflect.ValueOf(o).Elem()
	if err := Ensure(root, []int{1, 0}); err != nil {
		t.Fatal(err)
	}
	if o.Child == nil || o.Child.Port != 0 || o.Name != "kept" {
		t.Fatalf("%#v", o)
	}
	o.Child.Port = 7
	if err := Ensure(root, []int{1, 0}); err != nil {
		t.Fatal(err)
	}
	if o.Child.Port != 7 {
		t.Fatalf("ensure replaced the leaf: %d", o.Child.Port)
	}
}

func TestLookupNilPointer(t *testing.T) {
	t.Parallel()
	o := &outer{}
	root := reflect.ValueOf(o).Elem()
	if _, ok := Lookup(root, []int{1, 0}); ok {
		t.Fatal("nil pointer path should miss")
	}
	if err := Set(root, []int{0}, reflect.ValueOf("web")); err != nil {
		t.Fatal(err)
	}
	if o.Name != "web" {
		t.Fatalf("name = %q", o.Name)
	}
}

type speaker interface{ Speak() string }

type greeter struct{}

func (g greeter) Speak() string { return "hi" }

type pointerSpeaker struct{}

func (p *pointerSpeaker) Speak() string { return "ptr" }

func TestImplements(t *testing.T) {
	t.Parallel()
	iface := reflect.TypeOf((*speaker)(nil)).Elem()
	if !Implements(reflect.TypeOf(greeter{}), iface) {
		t.Fatal("value receiver should match")
	}
	if !Implements(reflect.TypeOf(pointerSpeaker{}), iface) {
		t.Fatal("pointer receiver should match on the value type")
	}
	if Implements(reflect.TypeOf(""), iface) {
		t.Fatal("string should not match")
	}
}
