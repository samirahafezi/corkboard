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
)

func TestHealthEndpoint(t *testing.T) {
	handler := NewHandler(Server{})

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

// failingServer is a Server whose health check returns an internal error.
type failingServer struct{ Server }

func (failingServer) GetHealth(context.Context, GetHealthRequestObject) (GetHealthResponseObject, error) {
	return nil, errors.New("database password is hunter2")
}

func TestHandlerErrorsAreHiddenFromClients(t *testing.T) {
	handler := NewHandler(failingServer{})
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

func TestRequestMagicLink(t *testing.T) {
	handler := NewHandler(Server{})

	tests := []struct {
		name        string
		body        string // empty means no body at all
		wantStatus  int
		wantMessage string // checked only when set
	}{
		{
			name:       "valid email is accepted",
			body:       `{"email":"sam@school.org"}`,
			wantStatus: http.StatusAccepted,
		},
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
