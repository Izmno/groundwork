package conf

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/Izmno/groundwork/internal/camel"
	"github.com/Izmno/groundwork/internal/walk"
)

// Validator is implemented by nested values that can check themselves after
// decoding. Load calls Validate on every value in the tree whose type has the
// method, including pointer receivers. A nil pointer is skipped.
//
// Validate may return an *Error to contribute several problems, each with its
// own variable name. Any other error becomes one problem on the value's path.
type Validator interface {
	Validate() error
}

var validatorType = reflect.TypeOf((*Validator)(nil)).Elem()

// leaf is one decoded value. index is the path from the root struct.
type leaf struct {
	env      string
	path     string
	index    []int
	typ      reflect.Type
	def      string
	hasDef   bool
	required bool
	secret   bool
	desc     string
	sep      string
	kv       string
	broken   bool
}

// group is a value that implements Validator. index is nil only for the root.
type group struct {
	path  string
	env   string
	index []int
	root  bool
}

type schema struct {
	leaves []*leaf
	groups []group
	byEnv  map[string]*leaf
}

type builder struct {
	opt      *settings
	problems []Problem
	schema   schema
}

func newBuilder(opt *settings) *builder {
	return &builder{
		opt: opt,
		schema: schema{
			byEnv: map[string]*leaf{},
		},
	}
}

func (b *builder) build(t reflect.Type) {
	var segs []string
	if b.opt.prefix != "" {
		segs = []string{b.opt.prefix}
	}
	b.walk(t, nil, nil, segs)
	if walk.Implements(t, validatorType) {
		b.schema.groups = append(b.schema.groups, group{
			path: typeLabel(t),
			env:  b.opt.prefix,
			root: true,
		})
	}
}

func (b *builder) walk(t reflect.Type, index []int, names, segs []string) {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return
	}
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		b.visit(sf, appendInt(index, i), names, segs)
	}
}

func (b *builder) visit(sf reflect.StructField, index []int, names, segs []string) {
	if sf.Name == "_" {
		return
	}
	descend := b.descend(sf.Type)
	// Unexported fields are invisible, except an embedded struct whose
	// exported fields are promoted to the outer value.
	if sf.PkgPath != "" && (!sf.Anonymous || !descend) {
		return
	}

	pathGuess := joinPath(names, sf.Name)
	et, err := parseEnvTag(sf.Tag)
	if err != nil {
		b.add(Problem{Op: OpTag, Path: pathGuess, Msg: err.Error(), Err: err})
		return
	}
	if et.skip {
		return
	}

	inline := et.inline || (et.wasAbsent && sf.Anonymous && descend)
	if inline {
		if !descend {
			b.add(Problem{Op: OpTag, Path: pathGuess, Msg: "env inline requires a nested struct"})
			return
		}
		nextNames := names
		if !sf.Anonymous {
			nextNames = appendStr(names, sf.Name)
		}
		if err := b.rejectValueTags(sf, strings.Join(nextNames, ".")); err != nil {
			b.add(Problem{Op: OpTag, Path: pathGuess, Msg: err.Error(), Err: err})
		}
		b.walk(sf.Type, index, nextNames, segs)
		b.noteValidator(sf.Type, index, fallbackPath(nextNames, sf.Name), strings.Join(segs, "_"))
		return
	}

	var nextSegs []string
	var envName string
	if et.absolute != "" {
		envName = et.absolute
		nextSegs = []string{et.absolute}
	} else {
		seg := et.segment
		if !et.hasName {
			seg = camel.EnvSegment(sf.Name)
		}
		if seg == "" {
			b.add(Problem{Op: OpTag, Path: pathGuess, Msg: "env segment is empty"})
			return
		}
		nextSegs = appendStr(segs, seg)
		envName = strings.Join(nextSegs, "_")
	}

	nextNames := names
	// Anonymous structs that are not flattened still promote their fields in
	// Go selectors, so the embedded type name is not part of the path.
	if !sf.Anonymous || !descend {
		nextNames = appendStr(names, sf.Name)
	}
	path := strings.Join(nextNames, ".")

	if descend {
		if err := b.rejectValueTags(sf, path); err != nil {
			b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: err.Error(), Err: err})
		}
		b.walk(sf.Type, index, nextNames, nextSegs)
		b.noteValidator(sf.Type, index, path, envName)
		return
	}

	b.addLeaf(sf, index, path, envName)
}

func (b *builder) addLeaf(sf reflect.StructField, index []int, path, envName string) {
	flags, err := parseConfTag(sf.Tag)
	if err != nil {
		b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: err.Error(), Err: err})
		return
	}
	def, hasDef := sf.Tag.Lookup("default")
	sep, hasSep := sf.Tag.Lookup("sep")
	kv, hasKV := sf.Tag.Lookup("kv")
	desc := sf.Tag.Get("desc")

	base := sf.Type
	if base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	switch base.Kind() {
	case reflect.Slice:
		if !hasSep {
			sep = ","
		}
		if hasKV {
			b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: "kv is only valid on a map"})
			return
		}
	case reflect.Map:
		if !hasSep {
			sep = ","
		}
		if !hasKV {
			kv = ":"
		}
	default:
		if hasSep || hasKV {
			b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: "sep and kv are only valid on a slice or a map"})
			return
		}
	}
	if (hasSep && sep == "") || (hasKV && kv == "") {
		b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: "sep and kv must not be empty"})
		return
	}

	f := &leaf{
		env:      envName,
		path:     path,
		index:    index,
		typ:      sf.Type,
		def:      def,
		hasDef:   hasDef,
		required: flags.required,
		secret:   flags.secret,
		desc:     desc,
		sep:      sep,
		kv:       kv,
	}
	if prev := b.schema.byEnv[envName]; prev != nil {
		prev.broken = true
		f.broken = true
		b.add(Problem{
			Op:   OpTag,
			Env:  envName,
			Path: path,
			Msg:  fmt.Sprintf("duplicate variable also used by %s", prev.path),
		})
	} else {
		b.schema.byEnv[envName] = f
	}
	b.schema.leaves = append(b.schema.leaves, f)
	b.noteValidator(sf.Type, index, path, envName)
}

func (b *builder) rejectValueTags(sf reflect.StructField, path string) error {
	flags, err := parseConfTag(sf.Tag)
	if err != nil {
		return err
	}
	if flags.required || flags.secret {
		return fmt.Errorf("required and secret belong on a value, not on struct %s", path)
	}
	if _, ok := sf.Tag.Lookup("default"); ok {
		return fmt.Errorf("default belongs on a value, not on struct %s", path)
	}
	if _, ok := sf.Tag.Lookup("sep"); ok {
		return fmt.Errorf("sep belongs on a slice or map, not on struct %s", path)
	}
	if _, ok := sf.Tag.Lookup("kv"); ok {
		return fmt.Errorf("kv belongs on a map, not on struct %s", path)
	}
	return nil
}

func fallbackPath(names []string, field string) string {
	if len(names) == 0 {
		return field
	}
	return strings.Join(names, ".")
}

func (b *builder) noteValidator(t reflect.Type, index []int, path, envName string) {
	if !walk.Implements(t, validatorType) {
		return
	}
	// Leaves that implement Validator are recorded by addLeaf. Calling this
	// again for the same index would validate twice. Groups are structs we
	// descended into, so their index is not a leaf.
	for _, g := range b.schema.groups {
		if !g.root && sameIndex(g.index, index) {
			return
		}
	}
	b.schema.groups = append(b.schema.groups, group{
		path:  path,
		env:   envName,
		index: append([]int(nil), index...),
	})
}

func (b *builder) add(p Problem) { b.problems = append(b.problems, p) }

func (b *builder) descend(t reflect.Type) bool {
	tt := t
	if tt.Kind() == reflect.Pointer {
		tt = tt.Elem()
	}
	if tt.Kind() != reflect.Struct {
		return false
	}
	if isKnownScalar(tt) || b.hasDecoder(t) || b.hasDecoder(tt) || isText(t) || isText(tt) {
		return false
	}
	return true
}

func (b *builder) hasDecoder(t reflect.Type) bool {
	_, ok := b.opt.decoders[t]
	return ok
}

func isKnownScalar(t reflect.Type) bool {
	switch t {
	case durationType, timeType, urlType, levelType:
		return true
	default:
		return false
	}
}

func isText(t reflect.Type) bool {
	return walk.Implements(t, textType)
}

func typeLabel(t reflect.Type) string {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Name() != "" {
		return t.Name()
	}
	return "config"
}

func joinPath(names []string, leaf string) string {
	if len(names) == 0 {
		return leaf
	}
	return strings.Join(names, ".") + "." + leaf
}

func appendInt(base []int, v int) []int {
	out := make([]int, len(base)+1)
	copy(out, base)
	out[len(base)] = v
	return out
}

func appendStr(base []string, v string) []string {
	out := make([]string, len(base)+1)
	copy(out, base)
	out[len(base)] = v
	return out
}

func sameIndex(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
