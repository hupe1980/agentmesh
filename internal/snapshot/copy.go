// Package snapshot isolates mutable, JSON-compatible application data.
package snapshot

import "reflect"

type visit struct {
	typ    reflect.Type
	ptr    uintptr
	length int
}

// Copy preserves Go types and recursively copies exported data. A custom
// copier may handle opaque values such as messages with private fields.
func Copy[T any](src T, custom func(any) (any, bool)) T {
	v := reflect.ValueOf(src)
	if !v.IsValid() {
		return src
	}
	return copyValue(v, custom, make(map[visit]reflect.Value)).Interface().(T)
}

func copyValue(v reflect.Value, custom func(any) (any, bool), seen map[visit]reflect.Value) reflect.Value {
	var key visit
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return v
		}
		return copyValue(v.Elem(), custom, seen)
	case reflect.Map, reflect.Slice, reflect.Pointer:
		if v.IsNil() {
			return v
		}
		key = visit{typ: v.Type(), ptr: v.Pointer()}
		if v.Kind() == reflect.Slice {
			key.length = v.Len()
		}
		if x, ok := seen[key]; ok {
			return x
		}
	}
	if custom != nil && v.CanInterface() {
		if x, ok := custom(v.Interface()); ok {
			return reflect.ValueOf(x)
		}
	}
	return copyData(v, key, custom, seen)
}

func copyData(v reflect.Value, key visit, custom func(any) (any, bool), seen map[visit]reflect.Value) reflect.Value {
	switch v.Kind() {
	case reflect.Pointer:
		x := reflect.New(v.Type().Elem())
		seen[key] = x
		x.Elem().Set(copyValue(v.Elem(), custom, seen))
		return x
	case reflect.Map:
		x := reflect.MakeMapWithSize(v.Type(), v.Len())
		seen[key] = x
		iter := v.MapRange()
		for iter.Next() {
			x.SetMapIndex(iter.Key(), copyValue(iter.Value(), custom, seen))
		}
		return x
	case reflect.Slice, reflect.Array:
		var x reflect.Value
		if v.Kind() == reflect.Array {
			x = reflect.New(v.Type()).Elem()
		} else {
			x = reflect.MakeSlice(v.Type(), v.Len(), v.Len())
			seen[key] = x
		}
		for i := 0; i < v.Len(); i++ {
			x.Index(i).Set(copyValue(v.Index(i), custom, seen))
		}
		return x
	case reflect.Struct:
		x := reflect.New(v.Type()).Elem()
		x.Set(v)
		for i := 0; i < v.NumField(); i++ {
			if x.Field(i).CanSet() {
				x.Field(i).Set(copyValue(v.Field(i), custom, seen))
			}
		}
		return x
	}
	return v
}
