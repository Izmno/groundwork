// Package walk holds small reflection helpers shared by groundwork.
// The helpers allocate nil pointers along a field path and test interface
// implementation, including pointer receivers.
package walk

import (
	"fmt"
	"reflect"
)

// Implements reports whether t or a pointer to t implements iface.
// Pointer receivers are included, so a value field whose method set lives on
// *T still matches.
func Implements(t, iface reflect.Type) bool {
	if t == nil || iface == nil {
		return false
	}
	if t.Implements(iface) {
		return true
	}
	if t.Kind() != reflect.Pointer && reflect.PointerTo(t).Implements(iface) {
		return true
	}
	return false
}

// Lookup returns the field at index without allocating nil pointers.
// ok is false when a pointer along the path is nil or the index is invalid.
// root must be a struct value.
func Lookup(root reflect.Value, index []int) (reflect.Value, bool) {
	if !root.IsValid() || root.Kind() != reflect.Struct || len(index) == 0 {
		return reflect.Value{}, false
	}
	v := root
	for n, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				return reflect.Value{}, false
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct || i < 0 || i >= v.NumField() {
			return reflect.Value{}, false
		}
		v = v.Field(i)
		if n == len(index)-1 {
			return v, true
		}
	}
	return reflect.Value{}, false
}

// Set assigns val to the field at index. Nil struct pointers along the path
// are allocated. root must be an addressable struct value.
func Set(root reflect.Value, index []int, val reflect.Value) error {
	field, err := ensure(root, index)
	if err != nil {
		return err
	}
	if !field.CanSet() {
		return fmt.Errorf("walk: field is not settable")
	}
	if !val.IsValid() {
		return fmt.Errorf("walk: cannot set an invalid value")
	}
	if val.Type() != field.Type() {
		if !val.Type().ConvertibleTo(field.Type()) {
			return fmt.Errorf("walk: cannot assign %s to %s", val.Type(), field.Type())
		}
		val = val.Convert(field.Type())
	}
	field.Set(val)
	return nil
}

// Ensure allocates nil struct pointers along index and leaves the leaf as it is.
// root must be an addressable struct value.
func Ensure(root reflect.Value, index []int) error {
	_, err := ensure(root, index)
	return err
}

func ensure(root reflect.Value, index []int) (reflect.Value, error) {
	if !root.IsValid() || root.Kind() != reflect.Struct {
		return reflect.Value{}, fmt.Errorf("walk: root must be a struct")
	}
	if len(index) == 0 {
		return reflect.Value{}, fmt.Errorf("walk: empty field index")
	}
	if !root.CanAddr() && !root.CanSet() {
		// A struct element taken from a pointer is addressable. Reject the
		// unaddressable case up front so the error is ours, not a panic.
		if root.Kind() == reflect.Struct && !canTakeFields(root) {
			return reflect.Value{}, fmt.Errorf("walk: root struct is not addressable")
		}
	}
	v := root
	for n, i := range index {
		if v.Kind() == reflect.Pointer {
			if v.IsNil() {
				if !v.CanSet() {
					return reflect.Value{}, fmt.Errorf("walk: nil pointer is not settable")
				}
				v.Set(reflect.New(v.Type().Elem()))
			}
			v = v.Elem()
		}
		if v.Kind() != reflect.Struct {
			return reflect.Value{}, fmt.Errorf("walk: expected struct, got %s", v.Kind())
		}
		if i < 0 || i >= v.NumField() {
			return reflect.Value{}, fmt.Errorf("walk: field index %d out of range", i)
		}
		f := v.Field(i)
		if n == len(index)-1 {
			return f, nil
		}
		v = f
	}
	return reflect.Value{}, fmt.Errorf("walk: empty field index")
}

func canTakeFields(v reflect.Value) bool {
	if v.NumField() == 0 {
		return v.CanAddr() || v.CanSet()
	}
	return v.Field(0).CanSet() || v.Field(0).CanAddr() || v.CanAddr()
}
