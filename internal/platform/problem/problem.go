// Package problem writes RFC 9457 problem details with the active trace ID.
package problem

import (
	"encoding/json"
	"log/slog"
	"net/http"

	"go.opentelemetry.io/otel/trace"
)

const ContentType = "application/problem+json"

type Problem struct {
	Type     string `json:"type"`
	Title    string `json:"title"`
	Status   int    `json:"status"`
	Detail   string `json:"detail,omitempty"`
	Instance string `json:"instance,omitempty"`
	TraceID  string `json:"traceId,omitempty"`
}

// New uses type about:blank with the status text as title (RFC 9457 4.2.1).
func New(status int, detail string) *Problem {
	return &Problem{
		Type:   "about:blank",
		Title:  http.StatusText(status),
		Status: status,
		Detail: detail,
	}
}

// Write sets the trace ID and defaults instance to the request path, kept
// percent-encoded because RFC 9457 3.1.5 requires a URI reference.
func (p *Problem) Write(w http.ResponseWriter, r *http.Request) {
	if sc := trace.SpanContextFromContext(r.Context()); sc.IsValid() {
		p.TraceID = sc.TraceID().String()
	}
	if p.Instance == "" {
		p.Instance = r.URL.EscapedPath()
	}
	w.Header().Set("Content-Type", ContentType)
	w.WriteHeader(p.Status)
	if err := json.NewEncoder(w).Encode(p); err != nil {
		slog.ErrorContext(r.Context(), "encode problem response", slog.Any("error", err))
	}
}

func Status(w http.ResponseWriter, r *http.Request, status int, detail string) {
	New(status, detail).Write(w, r)
}
