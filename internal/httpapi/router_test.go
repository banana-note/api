package httpapi

import (
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/banana-note/api/internal/document"
	"github.com/banana-note/api/internal/notes"
)

const testID = "11111111-1111-4111-8111-111111111111"

type fakeStore struct {
	calls int
	err   error
}

func (f *fakeStore) Get(context.Context, string) (notes.Note, error) {
	f.calls++
	return notes.Note{ID: testID, SchemaVersion: 2, Revision: 1, Content: document.Empty, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC()}, f.err
}
func (f *fakeStore) CreateIfAbsent(ctx context.Context, id string) (notes.Note, bool, error) {
	n, e := f.Get(ctx, id)
	return n, true, e
}
func (f *fakeStore) SaveIfRevision(ctx context.Context, id string, in notes.SaveInput) (notes.Note, error) {
	return f.Get(ctx, id)
}

func TestProtocolGuards(t *testing.T) {
	for _, tc := range []struct {
		name, method, path, body, media, origin, host, code string
		status                                              int
	}{
		{"create", "POST", "/api/notes", `{"id":"` + testID + `"}`, "application/json", "", "localhost", "", 201},
		{"duplicate", "POST", "/api/notes", `{"id":"` + testID + `","id":"` + testID + `"}`, "application/json", "", "localhost", "INVALID_REQUEST", 400},
		{"unknown field", "POST", "/api/notes", `{"id":"` + testID + `","title":"x"}`, "application/json", "", "localhost", "INVALID_REQUEST", 400},
		{"media", "POST", "/api/notes", `{}`, "text/plain", "", "localhost", "UNSUPPORTED_MEDIA_TYPE", 415},
		{"host", "GET", "/api/notes/" + testID, "", "", "", "evil.test", "LOCAL_ACCESS_REJECTED", 403},
		{"origin", "POST", "/api/notes", `{}`, "application/json", "https://evil.test", "localhost", "LOCAL_ACCESS_REJECTED", 403},
		{"bad id", "GET", "/api/notes/nope", "", "", "", "localhost", "INVALID_REQUEST", 400},
		{"method", "DELETE", "/api/notes/" + testID, "", "", "", "localhost", "METHOD_NOT_ALLOWED", 405},
		{"route", "GET", "/missing", "", "", "", "localhost", "ROUTE_NOT_FOUND", 404},
		{"null", "PUT", "/api/notes/" + testID, `{"schemaVersion":2,"expectedRevision":null,"content":{}}`, "application/json", "", "localhost", "INVALID_REQUEST", 400},
		{"decimal", "PUT", "/api/notes/" + testID, `{"schemaVersion":2.0,"expectedRevision":1,"content":{}}`, "application/json", "", "localhost", "INVALID_REQUEST", 400},
		{"schema", "PUT", "/api/notes/" + testID, `{"schemaVersion":1,"expectedRevision":1,"content":{}}`, "application/json", "", "localhost", "UNSUPPORTED_SCHEMA_VERSION", 422},
		{"content", "PUT", "/api/notes/" + testID, `{"schemaVersion":2,"expectedRevision":1,"content":{"type":"doc","content":[]}}`, "application/json", "", "localhost", "INVALID_CONTENT", 422},
		{"surrogate", "POST", "/api/notes", `{"id":"\ud800"}`, "application/json", "", "localhost", "INVALID_REQUEST", 400},
		{"large", "POST", "/api/notes", strings.Repeat(" ", maxBody+1), "application/json", "", "localhost", "PAYLOAD_TOO_LARGE", 413},
	} {
		t.Run(tc.name, func(t *testing.T) {
			store := &fakeStore{}
			r := New(notes.New(store), []string{"http://localhost:5173"}, slog.New(slog.NewTextHandler(io.Discard, nil)))
			req := httptest.NewRequest(tc.method, "http://"+tc.host+tc.path, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", tc.media)
			req.Header.Set("Origin", tc.origin)
			w := httptest.NewRecorder()
			r.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("%d: %s", w.Code, w.Body.String())
			}
			if tc.code != "" {
				var result struct {
					Error struct {
						Code    string
						Details map[string]any
					}
				}
				if err := json.Unmarshal(w.Body.Bytes(), &result); err != nil {
					t.Fatal(err)
				}
				if result.Error.Code != tc.code || result.Error.Details == nil {
					t.Fatal(w.Body.String())
				}
				if store.calls != 0 {
					t.Fatal("invalid request reached storage")
				}
			}
			if w.Header().Get("Cache-Control") != "no-store" {
				t.Fatal("cache")
			}
		})
	}
}

func TestStorageFailure(t *testing.T) {
	for _, code := range []string{"NOTE_NOT_FOUND", "REVISION_CONFLICT", "STORAGE_UNAVAILABLE", "STORED_CONTENT_INVALID", "STORED_SCHEMA_UNSUPPORTED"} {
		t.Run(code, func(t *testing.T) {
			r := New(notes.New(&fakeStore{err: notes.Fail(code)}), nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
			w := httptest.NewRecorder()
			r.ServeHTTP(w, httptest.NewRequest("GET", "http://localhost/api/notes/"+testID, nil))
			if w.Code != failures[code].status {
				t.Fatal(w.Code)
			}
		})
	}
}
