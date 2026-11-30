package contracts

import (
	"reflect"
	"strings"
)

var contractPackage = reflect.TypeOf(RecycleTarget{}).PkgPath()

// WithEmptySlices returns v with every nil slice of a required (non-omitempty) contract field replaced by an
// empty one, so responses match the generated TypeScript types that declare those arrays as always present
// (OLD-OPS-20). Values that are not contract structs are returned unchanged.
func WithEmptySlices(v any) any {
	if v == nil {
		return v
	}
	rv := reflect.ValueOf(v)
	t := rv.Type()
	for t != nil && (t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice) {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() != contractPackage {
		return v
	}
	out := reflect.New(rv.Type()).Elem()
	out.Set(rv)
	fill(out, 0)
	return out.Interface()
}

func fill(v reflect.Value, depth int) {
	if depth > 16 {
		return
	}
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			copied := reflect.New(v.Elem().Type())
			copied.Elem().Set(v.Elem())
			fill(copied.Elem(), depth+1)
			v.Set(copied)
		}
	case reflect.Slice:
		if v.IsNil() || v.Type().Elem().Kind() == reflect.Uint8 {
			return
		}
		copied := reflect.MakeSlice(v.Type(), v.Len(), v.Len())
		reflect.Copy(copied, v)
		for i := range copied.Len() {
			fill(copied.Index(i), depth+1)
		}
		v.Set(copied)
	case reflect.Struct:
		t := v.Type()
		for i := range t.NumField() {
			field := t.Field(i)
			if !field.IsExported() {
				continue
			}
			f := v.Field(i)
			tag := field.Tag.Get("json")
			if f.Kind() == reflect.Slice && f.IsNil() && f.Type().Elem().Kind() != reflect.Uint8 && tag != "-" && !strings.Contains(tag, "omitempty") {
				f.Set(reflect.MakeSlice(f.Type(), 0, 0))
				continue
			}
			fill(f, depth+1)
		}
	}
}
