package document

import (
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const SchemaVersion = 2

var Empty = json.RawMessage(`{"type":"doc","content":[{"type":"title"},{"type":"paragraph"}]}`)

type Error struct {
	Path  string
	Limit bool
}

func (e *Error) Error() string { return "invalid document at " + e.Path }

func Validate(raw json.RawMessage) error {
	v, err := Decode(raw)
	if err != nil {
		return &Error{"content", err == ErrDepth}
	}
	compact, err := json.Marshal(v)
	if err != nil || compactJSONSize(compact) > 1_000_000 {
		return &Error{"content", true}
	}
	nodes, chars := 0, 0
	var walk func(any, string, string, int) error
	walk = func(v any, path, parent string, index int) error {
		nodes++
		if nodes > 20_000 {
			return &Error{path, true}
		}
		m, ok := v.(map[string]any)
		if !ok {
			return &Error{path, false}
		}
		typ, ok := m["type"].(string)
		if !ok {
			return &Error{path + ".type", false}
		}
		bad := func() error { return &Error{path, false} }
		if parent == "" && typ != "doc" {
			return bad()
		}
		if parent == "doc" && !(typ == "paragraph" || typ == "heading" || typ == "title" && index == 0) {
			return bad()
		}
		if parent != "" && parent != "doc" && typ != "text" {
			return bad()
		}
		switch typ {
		case "text":
			if parent == "" || parent == "doc" || !Fields(m, "type", "text", "marks") {
				return bad()
			}
			s, ok := m["text"].(string)
			if !ok || s == "" || strings.ContainsRune(s, 0) {
				return bad()
			}
			chars += utf8.RuneCountInString(s)
			if chars > 200_000 {
				return &Error{path + ".text", true}
			}
			if marks, exists := m["marks"]; exists {
				a, ok := marks.([]any)
				if !ok || parent != "paragraph" && len(a) != 0 {
					return bad()
				}
				last := -1
				for _, mark := range a {
					obj, ok := mark.(map[string]any)
					if !ok || len(obj) != 1 {
						return bad()
					}
					name, ok := obj["type"].(string)
					rank, known := map[string]int{"bold": 0, "italic": 1, "strike": 2, "code": 3}[name]
					if !ok || !known || rank <= last || name == "code" && len(a) != 1 {
						return bad()
					}
					last = rank
				}
			}
			return nil
		case "doc", "title", "paragraph", "heading":
			if typ == "heading" {
				if !Fields(m, "type", "attrs", "content") {
					return bad()
				}
				a, ok := m["attrs"].(map[string]any)
				if !ok || len(a) != 1 {
					return bad()
				}
				level, ok := Integer(a["level"])
				if !ok || level < 1 || level > 6 {
					return &Error{path + ".attrs.level", false}
				}
			} else if !Fields(m, "type", "content") {
				return bad()
			}
			children, exists := m["content"]
			if !exists && typ != "doc" {
				return nil
			}
			a, ok := children.([]any)
			if !ok || typ == "doc" && len(a) == 0 {
				return bad()
			}
			for i, child := range a {
				if err := walk(child, fmt.Sprintf("%s.content[%d]", path, i), typ, i); err != nil {
					return err
				}
			}
			return nil
		default:
			return bad()
		}
	}
	return walk(v, "content", "", 0)
}

// compactJSONSize measures json.Marshal output using the browser's UTF-8
// encoding for characters that Go additionally escapes for HTML embedding.
func compactJSONSize(compact []byte) int {
	size := len(compact)
	for i := 0; i < len(compact); i++ {
		if compact[i] != '\\' {
			continue
		}
		i++ // Skip simple escapes, including literal backslashes.
		if compact[i] != 'u' {
			continue
		}
		switch string(compact[i : i+5]) {
		case "u0026", "u003c", "u003e":
			size -= 5 // Six bytes as an escape, one byte as UTF-8.
		case "u2028", "u2029":
			size -= 3 // Six bytes as an escape, three bytes as UTF-8.
		}
		i += 4
	}
	return size
}
