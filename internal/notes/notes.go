package notes

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"time"

	"github.com/banana-note/api/internal/document"
)

type Note struct {
	ID            string          `json:"id"`
	SchemaVersion int             `json:"schemaVersion"`
	Revision      int             `json:"revision"`
	Content       json.RawMessage `json:"content"`
	CreatedAt     time.Time       `json:"createdAt"`
	UpdatedAt     time.Time       `json:"updatedAt"`
}

type SaveInput struct {
	SchemaVersion    int
	ExpectedRevision int
	Content          json.RawMessage
}

type Error struct {
	Code    string
	Details map[string]any
	Cause   error
}

func (e *Error) Error() string { return e.Code }
func (e *Error) Unwrap() error { return e.Cause }
func Fail(code string) *Error  { return &Error{Code: code, Details: map[string]any{}} }

type Store interface {
	CreateIfAbsent(context.Context, string) (Note, bool, error)
	Get(context.Context, string) (Note, error)
	SaveIfRevision(context.Context, string, SaveInput) (Note, error)
}

var idPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func ValidID(id string) bool { return idPattern.MatchString(id) }

func ValidateStored(n Note) error {
	if n.SchemaVersion != document.SchemaVersion {
		return Fail("STORED_SCHEMA_UNSUPPORTED")
	}
	if err := document.Validate(n.Content); err != nil {
		return &Error{Code: "STORED_CONTENT_INVALID", Cause: err}
	}
	return nil
}

type Service struct{ store Store }

func New(store Store) *Service { return &Service{store: store} }

func (s *Service) Create(ctx context.Context, id string) (Note, bool, error) {
	if !ValidID(id) {
		return Note{}, false, Fail("INVALID_REQUEST")
	}
	n, created, err := s.store.CreateIfAbsent(ctx, id)
	if err == nil {
		err = ValidateStored(n)
	}
	return n, created, err
}

func (s *Service) Get(ctx context.Context, id string) (Note, error) {
	if !ValidID(id) {
		return Note{}, Fail("INVALID_REQUEST")
	}
	n, err := s.store.Get(ctx, id)
	if err == nil {
		err = ValidateStored(n)
	}
	return n, err
}

func (s *Service) Save(ctx context.Context, id string, in SaveInput) (Note, error) {
	if !ValidID(id) || in.ExpectedRevision < 1 || in.ExpectedRevision > 2147483647 {
		return Note{}, Fail("INVALID_REQUEST")
	}
	if in.SchemaVersion != document.SchemaVersion {
		return Note{}, Fail("UNSUPPORTED_SCHEMA_VERSION")
	}
	if err := document.Validate(in.Content); err != nil {
		e := Fail("INVALID_CONTENT")
		var de *document.Error
		if errors.As(err, &de) {
			e.Details["path"] = de.Path
			if de.Limit {
				e.Code = "CONTENT_LIMIT_EXCEEDED"
			}
		}
		return Note{}, e
	}
	return s.store.SaveIfRevision(ctx, id, in)
}
