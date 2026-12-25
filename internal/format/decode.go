// Copyright (c) 2026 Ryan Ven
// SPDX-License-Identifier: Apache-2.0

package format

import (
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

// Key is the path to a value in a tree, such as box, main, network.
type Key []string

func (k Key) String() string { return dottedName(k) }

// DecodeTOML parses a TOML document into the struct v points to, matching
// keys to fields by their `toml:"name"` tags (or field names, ignoring
// case). Keys with no matching field are returned, not treated as errors,
// so the caller can say how to fix them. A setting that is left out leaves
// its field as it was: a slice stays nil, while `x = []` makes it empty.
func DecodeTOML(data []byte, v any) ([]Key, error) {
	tree, err := ParseTOML(data)
	if err != nil {
		return nil, err
	}
	return Decode(tree, v, "toml")
}

// Decode copies a tree into the struct v points to, using struct tags named
// tag. It returns the keys no field took, sorted.
func Decode(tree map[string]any, v any, tag string) ([]Key, error) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Pointer || rv.IsNil() {
		return nil, fmt.Errorf("decode needs a non-nil pointer, not %T", v)
	}
	d := &decoder{tag: tag}
	if err := d.value(nil, tree, rv.Elem()); err != nil {
		return nil, err
	}
	sort.Slice(d.unknown, func(i, j int) bool { return d.unknown[i].String() < d.unknown[j].String() })
	return d.unknown, nil
}

type decoder struct {
	tag     string
	unknown []Key
}

// DecodeError says which setting has the wrong kind of value.
type DecodeError struct {
	Key     Key
	Message string
}

func (e *DecodeError) Error() string {
	if len(e.Key) == 0 {
		return e.Message
	}
	return e.Key.String() + ": " + e.Message
}

func (d *decoder) fail(path Key, format string, args ...any) error {
	return &DecodeError{Key: append(Key(nil), path...), Message: fmt.Sprintf(format, args...)}
}

var timeType = reflect.TypeOf(time.Time{})

func (d *decoder) value(path Key, src any, dst reflect.Value) error {
	if dst.Kind() == reflect.Pointer {
		if dst.IsNil() {
			dst.Set(reflect.New(dst.Type().Elem()))
		}
		return d.value(path, src, dst.Elem())
	}
	if dst.Kind() == reflect.Interface && dst.NumMethod() == 0 {
		dst.Set(reflect.ValueOf(src))
		return nil
	}
	if dst.Type() == timeType {
		t, ok := src.(time.Time)
		if !ok {
			return d.fail(path, "expected a date and time with an offset, found %s", kindName(src))
		}
		dst.Set(reflect.ValueOf(t))
		return nil
	}
	if s := reflect.ValueOf(src); s.IsValid() && s.Type() == dst.Type() {
		// LocalDate, LocalTime and LocalDateTime go straight across.
		switch src.(type) {
		case LocalDate, LocalTime, LocalDateTime:
			dst.Set(s)
			return nil
		}
	}
	switch dst.Kind() {
	case reflect.Struct:
		m, ok := src.(map[string]any)
		if !ok {
			return d.fail(path, "expected a table, found %s", kindName(src))
		}
		return d.structFields(path, m, dst)
	case reflect.Map:
		m, ok := src.(map[string]any)
		if !ok {
			return d.fail(path, "expected a table, found %s", kindName(src))
		}
		if dst.Type().Key().Kind() != reflect.String {
			return d.fail(path, "can't decode into a map keyed by %s", dst.Type().Key())
		}
		if dst.IsNil() {
			dst.Set(reflect.MakeMapWithSize(dst.Type(), len(m)))
		}
		for _, k := range sortedKeysOf(m) {
			elem := reflect.New(dst.Type().Elem()).Elem()
			if old := dst.MapIndex(reflect.ValueOf(k).Convert(dst.Type().Key())); old.IsValid() {
				elem.Set(old)
			}
			if err := d.value(append(path, k), m[k], elem); err != nil {
				return err
			}
			dst.SetMapIndex(reflect.ValueOf(k).Convert(dst.Type().Key()), elem)
		}
		return nil
	case reflect.Slice:
		list, ok := src.([]any)
		if !ok {
			return d.fail(path, "expected a list, found %s", kindName(src))
		}
		out := reflect.MakeSlice(dst.Type(), len(list), len(list))
		for i, item := range list {
			if err := d.value(path, item, out.Index(i)); err != nil {
				return err
			}
		}
		dst.Set(out)
		return nil
	case reflect.String:
		s, ok := src.(string)
		if !ok {
			return d.fail(path, "expected a string, found %s", kindName(src))
		}
		dst.SetString(s)
		return nil
	case reflect.Bool:
		b, ok := src.(bool)
		if !ok {
			return d.fail(path, "expected true or false, found %s", kindName(src))
		}
		dst.SetBool(b)
		return nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		n, ok := src.(int64)
		if !ok {
			return d.fail(path, "expected a whole number, found %s", kindName(src))
		}
		if dst.OverflowInt(n) {
			return d.fail(path, "%d is too large", n)
		}
		dst.SetInt(n)
		return nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		n, ok := src.(int64)
		if !ok {
			return d.fail(path, "expected a whole number, found %s", kindName(src))
		}
		if n < 0 || dst.OverflowUint(uint64(n)) {
			return d.fail(path, "%d is out of range", n)
		}
		dst.SetUint(uint64(n))
		return nil
	case reflect.Float32, reflect.Float64:
		switch n := src.(type) {
		case float64:
			if dst.OverflowFloat(n) {
				return d.fail(path, "%v is too large", n)
			}
			dst.SetFloat(n)
		case int64:
			// A whole number is a fine value for a number setting (cpus = 2).
			dst.SetFloat(float64(n))
		default:
			return d.fail(path, "expected a number, found %s", kindName(src))
		}
		return nil
	}
	return d.fail(path, "can't decode into %s", dst.Type())
}

// structFields fills a struct's fields from a table and notes the keys no
// field takes, with everything under them.
// A key that matches a field only when case is ignored is used too, but a
// key matching exactly is applied last, so it wins over one that differs
// only in case.
func (d *decoder) structFields(path Key, m map[string]any, dst reflect.Value) error {
	fields := d.fieldsOf(dst.Type())
	var folded, exact []string
	for _, k := range sortedKeysOf(m) {
		if _, ok := fields.exact[k]; ok {
			exact = append(exact, k)
		} else if _, ok := fields.find(k); ok {
			folded = append(folded, k)
		} else {
			d.noteUnknown(append(append(Key(nil), path...), k), m[k])
		}
	}
	for _, k := range append(folded, exact...) {
		i, _ := fields.find(k)
		if err := d.value(append(path, k), m[k], dst.Field(i)); err != nil {
			return err
		}
	}
	return nil
}

func (d *decoder) noteUnknown(path Key, v any) {
	d.unknown = append(d.unknown, path)
	if m, ok := v.(map[string]any); ok {
		for _, k := range sortedKeysOf(m) {
			d.noteUnknown(append(append(Key(nil), path...), k), m[k])
		}
	}
}

type fieldSet struct {
	exact map[string]int // tag or field name -> field index
	fold  map[string]int // the same, lower case
}

func (f fieldSet) find(k string) (int, bool) {
	if i, ok := f.exact[k]; ok {
		return i, true
	}
	i, ok := f.fold[strings.ToLower(k)]
	return i, ok
}

func (d *decoder) fieldsOf(t reflect.Type) fieldSet {
	f := fieldSet{exact: map[string]int{}, fold: map[string]int{}}
	for i := 0; i < t.NumField(); i++ {
		sf := t.Field(i)
		if !sf.IsExported() {
			continue
		}
		name := sf.Name
		if tag, ok := sf.Tag.Lookup(d.tag); ok {
			tagName, _, _ := strings.Cut(tag, ",")
			if tagName == "-" {
				continue
			}
			if tagName != "" {
				name = tagName
			}
		}
		f.exact[name] = i
		if _, taken := f.fold[strings.ToLower(name)]; !taken {
			f.fold[strings.ToLower(name)] = i
		}
	}
	return f
}

func sortedKeysOf(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// kindName names a tree value's kind for messages.
func kindName(v any) string {
	switch v.(type) {
	case string:
		return "a string"
	case int64:
		return "a whole number"
	case float64:
		return "a decimal number"
	case bool:
		return "true or false"
	case []any:
		return "a list"
	case map[string]any:
		return "a table"
	case time.Time, LocalDateTime:
		return "a date and time"
	case LocalDate:
		return "a date"
	case LocalTime:
		return "a time"
	}
	return fmt.Sprintf("%T", v)
}
