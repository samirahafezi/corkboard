package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/ratelimit"
)

func TestHealthEndpoint(t *testing.T) {
	handler := newTestHandler(t, Server{}, noSessions{})

	tests := []struct {
		name       string
		method     string
		wantStatus int
		wantBody   string
	}{
		{
			name:       "GET returns ok",
			method:     http.MethodGet,
			wantStatus: http.StatusOK,
			wantBody:   `{"status":"ok"}`,
		},
		{
			name:       "POST is not allowed",
			method:     http.MethodPost,
			wantStatus: http.StatusMethodNotAllowed,
		},
		{
			name:       "PUT is not allowed",
			method:     http.MethodPut,
			wantStatus: http.StatusMethodNotAllowed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(tt.method, "/health", nil)
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, tt.wantStatus)
			}

			if tt.wantBody != "" {
				if got := rec.Header().Get("Content-Type"); got != "application/json" {
					t.Errorf("Content-Type = %q, want %q", got, "application/json")
				}
				if got := strings.TrimSpace(rec.Body.String()); got != tt.wantBody {
					t.Errorf("body = %q, want %q", got, tt.wantBody)
				}
			}
		})
	}
}

// newTestHandler returns the API handler with a rate limit high enough that
// tests never reach it, unless they set their own.
func newTestHandler(t *testing.T, si StrictServerInterface, sessions SessionFinder) http.Handler {
	t.Helper()
	h, err := NewHandler(si, Options{Sessions: sessions, MagicLinkLimiter: ratelimit.New(1000, time.Minute, time.Now)})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}
	return h
}

// noSessions is a SessionFinder for tests that don't sign in.
type noSessions struct{}

func (noSessions) UserForSession(context.Context, string) (db.User, error) {
	return db.User{}, auth.ErrNoSession
}

// failingServer is a Server whose health check returns an internal error.
type failingServer struct{ Server }

func (failingServer) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return nil, errors.New("database password is hunter2")
}

func TestHandlerErrorsAreHiddenFromClients(t *testing.T) {
	handler := newTestHandler(t, failingServer{}, noSessions{})
	req := httptest.NewRequest(http.MethodGet, "/health", nil)
	rec := httptest.NewRecorder()

	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Errorf("status = %d, want %d", rec.Code, http.StatusInternalServerError)
	}
	if got := rec.Header().Get("Content-Type"); got != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", got)
	}
	want := `{"message":"Something went wrong. Please try again."}`
	if got := strings.TrimSpace(rec.Body.String()); got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if strings.Contains(rec.Body.String(), "hunter2") {
		t.Error("response leaked the internal error")
	}
}

// TestRequestMagicLinkRejectsBadRequests covers requests that never reach
// the auth service. Valid requests are covered in sign_in_test.go.
func TestRequestMagicLinkRejectsBadRequests(t *testing.T) {
	handler := newTestHandler(t, Server{}, noSessions{})

	tests := []struct {
		name        string
		body        string // empty means no body at all
		wantStatus  int
		wantMessage string // checked only when set
	}{
		{
			name:        "invalid email is rejected",
			body:        `{"email":"not-an-email"}`,
			wantStatus:  http.StatusBadRequest,
			wantMessage: "Enter a valid email address.",
		},
		{
			name:        "missing body is rejected",
			wantStatus:  http.StatusBadRequest,
			wantMessage: "The request body must be valid JSON.",
		},
		{
			name:        "malformed JSON is rejected",
			body:        `{"email":`,
			wantStatus:  http.StatusBadRequest,
			wantMessage: "The request body must be valid JSON.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var body io.Reader
			if tt.body != "" {
				body = strings.NewReader(tt.body)
			}
			req := httptest.NewRequest(http.MethodPost, "/auth/magic-link", body)
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()

			handler.ServeHTTP(rec, req)

			if rec.Code != tt.wantStatus {
				t.Errorf("status = %d, want %d (body %q)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantMessage != "" {
				var got Error
				if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
					t.Fatalf("decoding error body %q: %v", rec.Body.String(), err)
				}
				if got.Message != tt.wantMessage {
					t.Errorf("message = %q, want %q", got.Message, tt.wantMessage)
				}
			}
		})
	}
}
