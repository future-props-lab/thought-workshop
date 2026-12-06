package migration

import (
	"encoding/json"
	"io"
	"strings"
)

func readSourceValue(d *json.Decoder, depth int, budget *int) (any, error) {
	*budget--
	if *budget < 0 {
		return nil, ErrSourceBusiness
	}
	if depth > 64 {
		return nil, ErrSourceBusiness
	}
	t, e := d.Token()
	if e != nil {
		return nil, e
	}
	switch t {
	case json.Delim('{'):
		m := map[string]any{}
		for d.More() {
			k, e := d.Token()
			if e != nil {
				return nil, e
			}
			key, ok := k.(string)
			if !ok {
				return nil, ErrSourceBusiness
			}
			if _, ok = m[key]; ok {
				return nil, ErrSourceBusiness
			}
			v, e := readSourceValue(d, depth+1, budget)
			if e != nil {
				return nil, e
			}
			m[key] = v
		}
		_, e = d.Token()
		return m, e
	case json.Delim('['):
		a := []any{}
		for d.More() {
			v, e := readSourceValue(d, depth+1, budget)
			if e != nil {
				return nil, e
			}
			a = append(a, v)
		}
		_, e = d.Token()
		return a, e
	case json.Delim(']'), json.Delim('}'):
		return nil, ErrSourceBusiness
	default:
		return t, nil
	}
}
func decodeSourceJSON(raw []byte) (any, error) {
	d := json.NewDecoder(strings.NewReader(string(raw)))
	d.UseNumber()
	budget := 200000
	v, e := readSourceValue(d, 0, &budget)
	if e != nil {
		return nil, ErrSourceBusiness
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, ErrSourceBusiness
	}
	return v, nil
}
func sourceObject(v any) (map[string]any, error) {
	if v == nil {
		return map[string]any{}, nil
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, ErrSourceBusiness
	}
	return m, nil
}
func sourceArray(v any) ([]any, error) {
	if v == nil {
		return nil, nil
	}
	a, ok := v.([]any)
	if !ok {
		return nil, ErrSourceBusiness
	}
	return a, nil
}
func sourceText(v any) string {
	s, _ := v.(string)
	if b, ok := v.([]byte); ok {
		return string(b)
	}
	return s
}
