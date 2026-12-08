// Package httpjson writes JSON responses and maps request-body errors.
package httpjson

import (
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/y0f/gophling/v2/internal/platform/problem"
)

// Write marshals rather than streams so the bytes match what an idempotent
// replay stores: json.Encoder would append a newline.
func Write(w http.ResponseWriter, status int, v any) {
	body, err := json.Marshal(v)
	if err != nil {
		// Without the request there is no trace ID or instance to attach.
		slog.Error("encode JSON response", slog.Any("error", err))
		w.Header().Set("Content-Type", problem.ContentType)
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(problem.New(http.StatusInternalServerError, "internal server error"))
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// BodyError maps a body-read error to 413 for the size cap and 400 otherwise.
func BodyError(w http.ResponseWriter, r *http.Request, err error, badRequestMsg string) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		problem.Status(w, r, http.StatusRequestEntityTooLarge, "request body exceeds the size limit")
		return
	}
	problem.Status(w, r, http.StatusBadRequest, badRequestMsg)
}
