package hiddentoken

import (
	"encoding/json"
	"reflect"
)

// In returns v without the tokens in any of its texts, however deep. It never changes v, which others may still use: what
// holds a token is copied, and v itself comes back when nothing does.
func In[T any](v T) T {
	if out, changed := hideIn(reflect.ValueOf(&v).Elem()); changed {
		return out.Interface().(T)
	}
	return v
}

var rawJSON = reflect.TypeFor[json.RawMessage]()

func hideIn(v reflect.Value) (reflect.Value, bool) {
	switch v.Kind() {
	case reflect.String:
		s := v.String()
		if h := Hide(s); h != s {
			out := reflect.New(v.Type()).Elem()
			out.SetString(h)
			return out, true
		}
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return v, false
		}
		if elem, changed := hideIn(v.Elem()); changed {
			if v.Kind() == reflect.Interface {
				return elem, true
			}
			out := reflect.New(v.Type().Elem())
			out.Elem().Set(elem)
			return out, true
		}
	case reflect.Struct:
		out, changed := v, false
		for i := range v.NumField() {
			if !v.Type().Field(i).IsExported() {
				continue
			}
			if field, ok := hideIn(v.Field(i)); ok {
				if !changed {
					out, changed = reflect.New(v.Type()).Elem(), true
					out.Set(v)
				}
				out.Field(i).Set(field)
			}
		}
		return out, changed
	case reflect.Slice:
		if v.Type() == rawJSON { // a token needs no escape in JSON, and neither does what stands for it
			s := string(v.Bytes())
			if h := Hide(s); h != s {
				return reflect.ValueOf(json.RawMessage(h)), true
			}
			return v, false
		}
		if k := v.Type().Elem().Kind(); k != reflect.String && k != reflect.Struct && k != reflect.Interface && k != reflect.Map && k != reflect.Slice && k != reflect.Pointer {
			return v, false
		}
		out, changed := v, false
		for i := range v.Len() {
			if elem, ok := hideIn(v.Index(i)); ok {
				if !changed {
					out, changed = reflect.MakeSlice(v.Type(), v.Len(), v.Len()), true
					reflect.Copy(out, v)
				}
				out.Index(i).Set(elem)
			}
		}
		return out, changed
	case reflect.Map:
		out, changed := v, false
		for it := v.MapRange(); it.Next(); {
			key, k := hideIn(it.Key())
			val, x := hideIn(it.Value())
			if !k && !x {
				continue
			}
			if !changed {
				out, changed = reflect.MakeMapWithSize(v.Type(), v.Len()), true
				for all := v.MapRange(); all.Next(); {
					out.SetMapIndex(all.Key(), all.Value())
				}
			}
			if k {
				out.SetMapIndex(it.Key(), reflect.Value{})
			}
			out.SetMapIndex(key, val)
		}
		return out, changed
	}
	return v, false
}
