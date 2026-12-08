package httpjson

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/y0f/gophling/v2/internal/platform/problem"
)

// The body must match what an idempotent replay stores, which has no newline.
func TestWriteHasNoTrailingNewline(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, http.StatusCreated, map[string]string{"id": "1"})
	if rec.Code != http.StatusCreated || rec.Body.String() != `{"id":"1"}` {
		t.Errorf("got %d %q", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("content type = %q", ct)
	}
}

func TestBodyError(t *testing.T) {
	for _, tc := range []struct {
		err        error
		wantStatus int
		wantDetail string
	}{
		{&http.MaxBytesError{Limit: 1}, http.StatusRequestEntityTooLarge, "request body exceeds the size limit"},
		{errors.New("boom"), http.StatusBadRequest, "invalid JSON body"},
	} {
		rec := httptest.NewRecorder()
		BodyError(rec, httptest.NewRequest(http.MethodPost, "/", nil), tc.err, "invalid JSON body")
		if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantDetail) {
			t.Errorf("%v: got %d %s", tc.err, rec.Code, rec.Body)
		}
	}
}

func TestWriteMarshalFailureIsProblem(t *testing.T) {
	rec := httptest.NewRecorder()
	Write(rec, http.StatusOK, map[string]any{"bad": make(chan int)})
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != problem.ContentType {
		t.Errorf("content type = %q, want %s", ct, problem.ContentType)
	}
	if !strings.Contains(rec.Body.String(), `"status":500`) {
		t.Errorf("body = %s, want a problem document", rec.Body)
	}
}
