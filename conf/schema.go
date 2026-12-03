package conf

import (
	"fmt"
	"reflect"
	"runtime"
	"strings"

	"github.com/Izmno/groundwork/internal/camel"
	"github.com/Izmno/groundwork/internal/walk"
)

// Validator is implemented by nested values that can check themselves after
// decoding. Load calls Validate on every value in the tree whose type declares
// the method, including pointer receivers. A nil pointer is skipped.
//
// Embedding promotes Validate to the outer type. That promoted method runs
// once, on the type that declared it. An outer type that declares its own
// Validate still runs. Shadowing follows Go's method rules: the outer call
// dispatches to the outer method, and the embedded value is checked as well.
//
// Validate may return an *Error to contribute several problems, each with its
// own variable name. Those problems are copied as they are. An errors.Join is
// one problem per joined error. FieldError names a field of this value; Load
// resolves that name to the variable, including the prefix. A wrapper around
// an *Error or a join is opened so the pieces stay separate. Any other error
// becomes one problem on the value's path.
type Validator interface {
	Validate() error
}

var validatorType = reflect.TypeOf((*Validator)(nil)).Elem()

// leaf is one decoded value. index is the path from the root struct.
type leaf struct {
	env      string
	path     string
	index    []int
	steps    []nameStep
	typ      reflect.Type
	display  string
	def      string
	hasDef   bool
	required bool
	notEmpty bool
	secret   bool
	desc     string
	sep      string
	kv       string
	broken   bool
}

// nameStep is one Go field on the path from the root.
// anon is true when the field is embedded, so a bare name can still find it.
type nameStep struct {
	name string
	anon bool
}

// fieldRef is one variable as seen from a validating value.
// steps are relative to that value. index runs from the root.
type fieldRef struct {
	env    string
	path   string
	secret bool
	index  []int
	steps  []nameStep
}

// group is a value that implements Validator. index is nil only for the root.
// fields maps a Go field path, relative to this value, to its variable.
type group struct {
	path   string
	env    string
	index  []int
	root   bool
	steps  []nameStep
	fields map[string]fieldRef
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
	// covered is true when an embedded field already runs the method that
	// embedding would promote onto the root.
	covered := b.walk(t, nil, nil, segs, nil)
	b.noteRootValidator(t, covered)
	b.indexFields()
}

func (b *builder) walk(t reflect.Type, index []int, names, segs []string, steps []nameStep) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct {
		return false
	}
	covered := false
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if b.visit(sf, appendInt(index, i), names, segs, steps) {
			covered = true
		}
	}
	return covered
}

func (b *builder) visit(sf reflect.StructField, index []int, names, segs []string, steps []nameStep) bool {
	if sf.Name == "_" {
		return false
	}
	descend := b.descend(sf.Type)
	// Unexported fields are invisible, except an embedded struct whose
	// exported fields are promoted to the outer value.
	if sf.PkgPath != "" && (!sf.Anonymous || !descend) {
		return false
	}

	nextSteps := appendStep(steps, nameStep{name: sf.Name, anon: sf.Anonymous})
	pathGuess := joinPath(names, sf.Name)
	et, err := parseEnvTag(sf.Tag)
	if err != nil {
		b.add(Problem{Op: OpTag, Path: pathGuess, Msg: err.Error(), Err: err})
		return false
	}
	if et.skip {
		return false
	}

	inline := et.inline || (et.wasAbsent && sf.Anonymous && descend)
	if inline {
		if !descend {
			b.add(Problem{Op: OpTag, Path: pathGuess, Msg: "env inline requires a nested struct"})
			return false
		}
		nextNames := names
		if !sf.Anonymous {
			nextNames = appendStr(names, sf.Name)
		}
		if err := b.rejectValueTags(sf, strings.Join(nextNames, ".")); err != nil {
			b.add(Problem{Op: OpTag, Path: pathGuess, Msg: err.Error(), Err: err})
		}
		covered := b.walk(sf.Type, index, nextNames, segs, nextSteps)
		return b.noteFieldValidator(sf, index, fallbackPath(nextNames, sf.Name), strings.Join(segs, "_"), true, covered, nextSteps)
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
			return false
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
		covered := b.walk(sf.Type, index, nextNames, nextSegs, nextSteps)
		return b.noteFieldValidator(sf, index, path, envName, true, covered, nextSteps)
	}

	return b.addLeaf(sf, index, path, envName, nextSteps)
}

func (b *builder) addLeaf(sf reflect.StructField, index []int, path, envName string, steps []nameStep) bool {
	flags, err := parseConfTag(sf.Tag)
	if err != nil {
		b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: err.Error(), Err: err})
		return false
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
			return false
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
			return false
		}
	}
	if (hasSep && sep == "") || (hasKV && kv == "") {
		b.add(Problem{Op: OpTag, Env: envName, Path: path, Msg: "sep and kv must not be empty"})
		return false
	}
	if flags.notEmpty && !notEmptyType(sf.Type) {
		b.add(Problem{
			Op:   OpTag,
			Env:  envName,
			Path: path,
			Msg:  "notempty is only valid on a string, slice, or map, or a pointer to one of those",
		})
		return false
	}

	f := &leaf{
		env:      envName,
		path:     path,
		index:    index,
		steps:    cloneSteps(steps),
		typ:      sf.Type,
		display:  typeName(sf.Type, sep, kv, b.opt.decoders),
		def:      def,
		hasDef:   hasDef,
		required: flags.required,
		notEmpty: flags.notEmpty,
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
	// A leaf is not walked, so a method it only has through embedding is the
	// one call for that value.
	return b.noteFieldValidator(sf, index, path, envName, false, false, steps)
}

func (b *builder) rejectValueTags(sf reflect.StructField, path string) error {
	flags, err := parseConfTag(sf.Tag)
	if err != nil {
		return err
	}
	if flags.notEmpty {
		return fmt.Errorf("notempty belongs on a value, not on struct %s", path)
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

// notEmptyType reports whether notempty can describe t.
// One pointer is unwrapped. A further pointer, and every other kind, is not
// an empty string or an empty collection.
func notEmptyType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.String, reflect.Slice, reflect.Map:
		return true
	default:
		return false
	}
}

func fallbackPath(names []string, field string) string {
	if len(names) == 0 {
		return field
	}
	return strings.Join(names, ".")
}

// noteRootValidator records the root when its Validate is not already run by
// an embedded field. A promoted method is that field's method.
func (b *builder) noteRootValidator(t reflect.Type, covered bool) {
	if !walk.Implements(t, validatorType) {
		return
	}
	if declaresValidator(t) || !covered {
		b.addGroup(typeLabel(t), b.opt.prefix, nil, true, nil)
	}
}

// noteFieldValidator records sf when Validate should run on this value.
// The bool reports whether an embedded field already runs the method that
// embedding would promote onto the parent. Named fields do not promote, so
// they report false even when they are recorded.
//
// descended is false for a leaf. coveredByChild is true when a field inside
// sf already runs the method sf would only have through promotion.
// An unexported field is not callable from another package, so its method is
// left for the nearest exported parent that promotes it.
func (b *builder) noteFieldValidator(sf reflect.StructField, index []int, path, envName string, descended, coveredByChild bool, steps []nameStep) bool {
	if !walk.Implements(sf.Type, validatorType) {
		return false
	}
	own := declaresValidator(sf.Type)
	callable := sf.PkgPath == ""
	// A declared method runs on this field when conf can call it. A promoted
	// method runs here only when no child already runs it, and only on a leaf
	// or on the nearest exported value that can host the call.
	record := false
	if own {
		record = callable
	} else if callable && (!descended || !coveredByChild) {
		record = true
	}
	if record {
		b.addGroup(path, envName, index, false, steps)
	}
	if !sf.Anonymous {
		return false
	}
	if own {
		return record
	}
	return coveredByChild || record
}

func (b *builder) addGroup(path, envName string, index []int, root bool, steps []nameStep) {
	g := group{
		path:  path,
		env:   envName,
		index: append([]int(nil), index...),
		root:  root,
		steps: cloneSteps(steps),
	}
	for _, prev := range b.schema.groups {
		if !prev.root && !g.root && sameIndex(prev.index, g.index) {
			return
		}
	}
	b.schema.groups = append(b.schema.groups, g)
}

// generatedMethodFile is the file name the Go compiler gives a method wrapper.
// Promotion wrappers and the pointer-receiver adapter for a value method use
// it. A method declared on the type keeps the user's source file.
const generatedMethodFile = "<autogenerated>"

// declaresValidator reports whether t itself declares Validate.
// A method that is only promoted from an embedded field does not count.
func declaresValidator(t reflect.Type) bool {
	if t == nil || !walk.Implements(t, validatorType) {
		return false
	}
	base := t
	for base.Kind() == reflect.Pointer {
		base = base.Elem()
	}
	// Interfaces and non-structs have no embedded fields to promote from.
	if base.Kind() != reflect.Struct {
		return true
	}
	return methodDeclared(base, "Validate") || methodDeclared(reflect.PointerTo(base), "Validate")
}

// methodDeclared reports whether t's method set contains name as a method
// written on t. reflect includes promoted methods and does not name the
// declaring type, so wrappers are recognized by the compiler's file name.
// When the position cannot be read, the method is treated as declared so a
// validator is not dropped.
func methodDeclared(t reflect.Type, name string) bool {
	m, ok := t.MethodByName(name)
	if !ok || !m.Func.IsValid() || m.Func.Kind() != reflect.Func || m.Func.IsNil() {
		return false
	}
	fn := runtime.FuncForPC(m.Func.Pointer())
	if fn == nil {
		return true
	}
	file, _ := fn.FileLine(fn.Entry())
	if file == "" {
		return true
	}
	return file != generatedMethodFile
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

func appendStep(base []nameStep, v nameStep) []nameStep {
	out := make([]nameStep, len(base)+1)
	copy(out, base)
	out[len(base)] = v
	return out
}

func cloneSteps(steps []nameStep) []nameStep {
	if len(steps) == 0 {
		return nil
	}
	out := make([]nameStep, len(steps))
	copy(out, steps)
	return out
}

// indexFields records each variable on every validating value that contains it.
// The key is the Go field path relative to that value, so FieldError can name
// "BatchSize" or "DB.URL" without knowing the prefix.
func (b *builder) indexFields() {
	for i := range b.schema.groups {
		b.schema.groups[i].fields = map[string]fieldRef{}
	}
	for _, leaf := range b.schema.leaves {
		b.attachField(leaf.steps, fieldRef{
			env:    leaf.env,
			path:   leaf.path,
			secret: leaf.secret,
			index:  append([]int(nil), leaf.index...),
		})
	}
}

func (b *builder) attachField(steps []nameStep, ref fieldRef) {
	for i := range b.schema.groups {
		g := &b.schema.groups[i]
		rel, key, ok := relativeField(g.steps, steps)
		if !ok {
			continue
		}
		if _, exists := g.fields[key]; exists {
			continue
		}
		ref.steps = rel
		g.fields[key] = ref
	}
}

// relativeField returns the steps of node that sit inside group, and the
// dot path those steps spell. ok is false when node is not under group.
func relativeField(group, node []nameStep) ([]nameStep, string, bool) {
	if len(node) <= len(group) {
		return nil, "", false
	}
	for i := range group {
		if group[i].name != node[i].name {
			return nil, "", false
		}
	}
	rel := cloneSteps(node[len(group):])
	names := make([]string, len(rel))
	for i, step := range rel {
		names[i] = step.name
	}
	return rel, strings.Join(names, "."), true
}
