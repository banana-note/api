package postgres

import (
	"context"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/banana-note/api/internal/document"
	"github.com/banana-note/api/internal/notes"
	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type jsonBody []byte

func (j jsonBody) Value() (driver.Value, error) { return string(j), nil }
func (j *jsonBody) Scan(v any) error {
	switch b := v.(type) {
	case []byte:
		*j = append((*j)[:0], b...)
	case string:
		*j = append((*j)[:0], b...)
	default:
		return errors.New("invalid JSONB column")
	}
	return nil
}

type record struct {
	ID            string `gorm:"primaryKey;type:uuid"`
	SchemaVersion int
	Revision      int
	Content       jsonBody  `gorm:"type:jsonb"`
	CreatedAt     time.Time `gorm:"autoCreateTime:false;default:statement_timestamp()"`
	UpdatedAt     time.Time `gorm:"autoUpdateTime:false;default:statement_timestamp()"`
}

func (record) TableName() string { return "notes" }
func (r record) note() notes.Note {
	return notes.Note{ID: r.ID, SchemaVersion: r.SchemaVersion, Revision: r.Revision,
		Content: json.RawMessage(r.Content), CreatedAt: r.CreatedAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}
}

type Store struct {
	db       *gorm.DB
	validate func(notes.Note) error
}

func New(db *gorm.DB, validate func(notes.Note) error) *Store {
	return &Store{db: db, validate: validate}
}

func storageError(err error) error {
	if err == nil {
		return nil
	}
	var domain *notes.Error
	if errors.As(err, &domain) {
		return err
	}
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return notes.Fail("NOTE_NOT_FOUND")
	}
	var pg *pgconn.PgError
	code := "STORAGE_UNAVAILABLE"
	if errors.As(err, &pg) && !strings.HasPrefix(pg.Code, "08") && !strings.HasPrefix(pg.Code, "57") && !strings.HasPrefix(pg.Code, "53") {
		code = "INTERNAL_ERROR"
	}
	return &notes.Error{Code: code, Cause: err}
}

func (s *Store) CreateIfAbsent(ctx context.Context, id string) (notes.Note, bool, error) {
	r := record{ID: id, SchemaVersion: document.SchemaVersion, Revision: 1, Content: jsonBody(document.Empty)}
	result := s.db.WithContext(ctx).Clauses(clause.OnConflict{Columns: []clause.Column{{Name: "id"}}, DoNothing: true}, clause.Returning{}).Create(&r)
	if result.Error != nil {
		return notes.Note{}, false, storageError(result.Error)
	}
	if result.RowsAffected == 0 {
		n, err := s.Get(ctx, id)
		return n, false, err
	}
	return r.note(), true, nil
}

func (s *Store) Get(ctx context.Context, id string) (notes.Note, error) {
	var r record
	err := s.db.WithContext(ctx).Where("id = ?", id).Take(&r).Error
	return r.note(), storageError(err)
}

func (s *Store) SaveIfRevision(ctx context.Context, id string, in notes.SaveInput) (notes.Note, error) {
	var result record
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		var old record
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).Where("id = ?", id).Take(&old).Error; err != nil {
			return err
		}
		if err := s.validate(old.note()); err != nil {
			return err
		}
		if old.Revision != in.ExpectedRevision {
			e := notes.Fail("REVISION_CONFLICT")
			e.Details["currentRevision"] = old.Revision
			return e
		}
		if old.Revision == 2147483647 {
			return notes.Fail("REVISION_LIMIT_REACHED")
		}
		q := tx.Model(&result).Clauses(clause.Returning{}).
			Where("id = ? AND revision = ?", id, in.ExpectedRevision).
			Updates(map[string]any{"content": jsonBody(in.Content), "schema_version": in.SchemaVersion,
				"revision": gorm.Expr("revision + 1"), "updated_at": gorm.Expr("statement_timestamp()")})
		if q.Error != nil {
			return q.Error
		}
		if q.RowsAffected != 1 {
			return notes.Fail("INTERNAL_ERROR")
		}
		return nil
	})
	return result.note(), storageError(err)
}
