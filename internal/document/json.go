package document

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"unicode/utf8"
)

var ErrJSON = errors.New("invalid JSON")
var ErrDepth = errors.New("JSON nesting limit exceeded")

// Decode rejects the lossy cases accepted by encoding/json: duplicate keys,
// invalid UTF-8 and lone UTF-16 surrogate escapes. Numbers retain their spelling.
func Decode(raw []byte) (any, error) {
	if !utf8.Valid(raw) || !validEscapes(raw) {
		return nil, ErrJSON
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	v, err := value(d, 0)
	if err != nil {
		return nil, err
	}
	if _, err = d.Token(); err != io.EOF {
		return nil, ErrJSON
	}
	return v, nil
}

func value(d *json.Decoder, depth int) (any, error) {
	t, err := d.Token()
	if err != nil {
		return nil, ErrJSON
	}
	switch x := t.(type) {
	case json.Delim:
		if depth >= 16 {
			return nil, ErrDepth
		}
		switch x {
		case '{':
			m := map[string]any{}
			for d.More() {
				k, err := d.Token()
				key, ok := k.(string)
				if err != nil || !ok {
					return nil, ErrJSON
				}
				if _, exists := m[key]; exists {
					return nil, ErrJSON
				}
				v, err := value(d, depth+1)
				if err != nil {
					return nil, err
				}
				m[key] = v
			}
			end, err := d.Token()
			if err != nil || end != json.Delim('}') {
				return nil, ErrJSON
			}
			return m, nil
		case '[':
			a := []any{}
			for d.More() {
				v, err := value(d, depth+1)
				if err != nil {
					return nil, err
				}
				a = append(a, v)
			}
			end, err := d.Token()
			if err != nil || end != json.Delim(']') {
				return nil, ErrJSON
			}
			return a, nil
		}
		return nil, ErrJSON
	default:
		return t, nil
	}
}

func validEscapes(raw []byte) bool {
	// Ordinary JSON syntax is checked by the decoder. Here inspect only string
	// escapes, skipping escaped backslashes so "\\uD800" remains legal text.
	inside := false
	for i := 0; i < len(raw); i++ {
		if raw[i] == '"' {
			inside = !inside
		} else if inside && raw[i] == '\\' {
			i++
			if i >= len(raw) {
				return false
			}
			if raw[i] != 'u' {
				continue
			}
			if i+4 >= len(raw) {
				return false
			}
			n, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
			if err != nil {
				return false
			}
			i += 4
			if n >= 0xDC00 && n <= 0xDFFF {
				return false
			}
			if n >= 0xD800 && n <= 0xDBFF {
				if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
					return false
				}
				low, err := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
				if err != nil || low < 0xDC00 || low > 0xDFFF {
					return false
				}
				i += 6
			}
		}
	}
	return true
}

func Integer(v any) (int, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	i, err := strconv.ParseInt(string(n), 10, 32)
	return int(i), err == nil
}

func Fields(m map[string]any, allowed ...string) bool {
	for k := range m {
		found := false
		for _, a := range allowed {
			if k == a {
				found = true
			}
		}
		if !found {
			return false
		}
	}
	return true
}
