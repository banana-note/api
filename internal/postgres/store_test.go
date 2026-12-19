package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/banana-note/api/internal/document"
	"github.com/banana-note/api/internal/notes"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("TEST_DATABASE_URL not set; real Postgres tests not run")
	}
	u, err := url.Parse(dsn)
	if err != nil || u.Hostname() != "127.0.0.1" || strings.TrimPrefix(u.Path, "/") != "banana_note_test" {
		t.Fatal("refusing non-dedicated test database")
	}
	db, err := gorm.Open(postgres.Open(dsn), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("test database connection failed")
	}
	pool, _ := db.DB()
	pool.SetMaxOpenConns(8)
	t.Cleanup(func() { pool.Close() })
	return db
}
func errorCode(err error) string {
	var e *notes.Error
	if errors.As(err, &e) {
		return e.Code
	}
	return fmt.Sprint(err)
}
func TestPostgresPersistence(t *testing.T) {
	db := testDB(t)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	s := New(db, notes.ValidateStored)
	id := fmt.Sprintf("%08x-1111-4111-8111-111111111111", uint32(time.Now().UnixNano()))
	t.Cleanup(func() { db.Where("id = ?", id).Delete(&record{}) })
	var wg sync.WaitGroup
	results := make(chan bool, 8)
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() { defer wg.Done(); _, created, err := s.CreateIfAbsent(ctx, id); results <- created; errs <- err }()
	}
	wg.Wait()
	close(results)
	close(errs)
	count := 0
	for v := range results {
		if v {
			count++
		}
	}
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if count != 1 {
		t.Fatalf("created=%d", count)
	}
	original, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	body := json.RawMessage(`{"type":"doc","content":[{"type":"title","content":[{"type":"text","text":"中文😀"}]},{"type":"heading","attrs":{"level":6},"content":[{"type":"text","text":"H6"}]},{"type":"paragraph","content":[{"type":"text","text":"正文","marks":[{"type":"bold"},{"type":"italic"},{"type":"strike"}]},{"type":"text","text":"code","marks":[{"type":"code"}]}]}]}`)
	writeErrors := make(chan error, 2)
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := s.SaveIfRevision(ctx, id, notes.SaveInput{SchemaVersion: 2, ExpectedRevision: 1, Content: body})
			writeErrors <- err
		}()
	}
	wg.Wait()
	close(writeErrors)
	success, conflicts := 0, 0
	for err := range writeErrors {
		if err == nil {
			success++
		} else if errorCode(err) == "REVISION_CONFLICT" {
			conflicts++
		} else {
			t.Fatal(err)
		}
	}
	if success != 1 || conflicts != 1 {
		t.Fatalf("success=%d conflicts=%d", success, conflicts)
	}
	saved, err := s.Get(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Revision != 2 || !saved.CreatedAt.Equal(original.CreatedAt) || document.Validate(saved.Content) != nil {
		t.Fatal("roundtrip metadata")
	}
	duplicate, created, err := s.CreateIfAbsent(ctx, id)
	if err != nil || created || duplicate.Revision != 2 || !duplicate.UpdatedAt.Equal(saved.UpdatedAt) {
		t.Fatal("duplicate changed record")
	}
	// Use a separate connection pool to prove the committed value is visible.
	other := New(testDB(t), notes.ValidateStored)
	read, err := other.Get(ctx, id)
	if err != nil || read.Revision != 2 {
		t.Fatal("independent connection read")
	}
	for _, mutate := range []struct {
		values map[string]any
		code   string
	}{
		{map[string]any{"schema_version": 99}, "STORED_SCHEMA_UNSUPPORTED"},
		{map[string]any{"schema_version": 2, "content": jsonBody(`{"type":"doc","content":[]}`)}, "STORED_CONTENT_INVALID"},
	} {
		if err := db.Model(&record{}).Where("id = ?", id).Updates(mutate.values).Error; err != nil {
			t.Fatal(err)
		}
		_, err := s.SaveIfRevision(ctx, id, notes.SaveInput{SchemaVersion: 2, ExpectedRevision: 2, Content: document.Empty})
		if errorCode(err) != mutate.code {
			t.Fatalf("protection: %v", err)
		}
	}
	if err := db.Model(&record{}).Where("id = ?", id).Updates(map[string]any{"content": jsonBody(document.Empty), "revision": 2147483647}).Error; err != nil {
		t.Fatal(err)
	}
	_, err = s.SaveIfRevision(ctx, id, notes.SaveInput{SchemaVersion: 2, ExpectedRevision: 2147483647, Content: document.Empty})
	if errorCode(err) != "REVISION_LIMIT_REACHED" {
		t.Fatal(err)
	}
}
