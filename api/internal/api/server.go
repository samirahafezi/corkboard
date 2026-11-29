package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
)

// Server implements the handlers defined by the OpenAPI contract.
type Server struct{}

var _ StrictServerInterface = Server{}

// NewHandler returns the HTTP handler for the API. Errors that happen outside
// the handlers still use the {"message": "..."} shape.
func NewHandler(si StrictServerInterface) http.Handler {
	return Handler(NewStrictHandlerWithOptions(si, nil, StrictHTTPServerOptions{
		// The request body couldn't be read as JSON, so the handler never ran.
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, http.StatusBadRequest, "The request body must be valid JSON.")
		},
		// A handler returned an error. Log it, but never send its details to
		// the client, since they could reveal internals such as database errors.
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
			writeError(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
		},
	}))
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

// GetHealth reports that the API is running.
func (s Server) GetHealth(ctx context.Context, request GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: Ok}, nil
}
