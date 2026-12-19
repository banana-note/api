package document

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

func TestSharedFixtures(t *testing.T) {
	raw, err := os.ReadFile("../../testdata/document-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	var data struct {
		Cases []struct {
			Name    string
			Valid   bool
			Content json.RawMessage
		}
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	for _, c := range data.Cases {
		t.Run(c.Name, func(t *testing.T) {
			err := Validate(c.Content)
			if (err == nil) != c.Valid {
				t.Fatalf("valid=%v error=%v", c.Valid, err)
			}
		})
	}
}

func TestStrictJSON(t *testing.T) {
	for _, raw := range []string{`{"a":1,"a":2}`, `{"a":{"b":1,"b":2}}`, `{} {}`, `{"a":"\ud800"}`, `{"a":"\udc00"}`, "{\"x\":\"\xff\"}", `{"a":01}`} {
		t.Run(raw, func(t *testing.T) {
			if _, err := Decode([]byte(raw)); err == nil {
				t.Fatal("accepted lossy JSON")
			}
		})
	}
	for _, raw := range []string{`{"text":"中文😀"}`, `{"text":"\ud83d\ude00"}`, `{"text":"\\ud800"}`, `{"a":1}`} {
		if _, err := Decode([]byte(raw)); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
	_, err := Decode([]byte(strings.Repeat("[", 17) + "0" + strings.Repeat("]", 17)))
	if !errors.Is(err, ErrDepth) {
		t.Fatalf("depth: %v", err)
	}
}

func TestLimits(t *testing.T) {
	doc := func(text string) []byte {
		b, _ := json.Marshal(map[string]any{"type": "doc", "content": []any{map[string]any{"type": "paragraph", "content": []any{map[string]any{"type": "text", "text": text}}}}})
		return b
	}
	if err := Validate(doc(strings.Repeat("😀", 200_000))); err != nil {
		t.Fatal(err)
	}
	if err := Validate(doc(strings.Repeat("a", 200_001))); err == nil {
		t.Fatal("text limit")
	}
	children := make([]any, 20_000)
	for i := range children {
		children[i] = map[string]any{"type": "paragraph"}
	}
	b, _ := json.Marshal(map[string]any{"type": "doc", "content": children})
	if err := Validate(b); err == nil {
		t.Fatal("node limit")
	}
	if err := Validate(doc("\x00")); err == nil {
		t.Fatal("NUL")
	}
}

func TestCompactJSONByteLimit(t *testing.T) {
	const prefix = `{"type":"doc","content":[`
	const textPrefix = `{"type":"paragraph","content":[{"type":"text","text":"`
	const suffix = `"}]}]}`
	// Mix real code points, escaped controls, and literal escape spellings.
	extras := "<>&\u2028\u2029" + `\\u0026\\u2028\\u2029\\\"\u0001`
	head := prefix + strings.Repeat(`{"type":"paragraph"},`, 15_000) + textPrefix + extras
	remaining := 1_000_000 - len(head) - len(suffix)
	atLimit := head + strings.Repeat("😀", remaining/4) + strings.Repeat("a", remaining%4) + suffix

	if err := Validate([]byte(atLimit)); err != nil {
		t.Fatalf("exactly %d UTF-8 bytes: %v", len(atLimit), err)
	}

	escaped := strings.NewReplacer("<", `\u003c`, ">", `\u003e`, "&", `\u0026`, "\u2028", `\u2028`, "\u2029", `\u2029`).Replace(atLimit)
	if err := Validate([]byte(escaped)); err != nil {
		t.Fatalf("same document with escaped transport characters: %v", err)
	}

	tooLarge := " \n" + strings.TrimSuffix(atLimit, suffix) + "a" + suffix
	var limit *Error
	if err := Validate([]byte(tooLarge)); !errors.As(err, &limit) || !limit.Limit || limit.Path != "content" {
		t.Fatalf("one extra content byte: got %v, want content size limit", err)
	}
}
