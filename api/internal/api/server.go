package api

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/users"
)

// Server implements the handlers defined by the OpenAPI contract.
type Server struct {
	Auth *auth.Service
	// SecureCookies sets the Secure flag on the session cookie, so browsers
	// only send it over HTTPS. It is off only for local development over HTTP.
	SecureCookies bool
}

var _ StrictServerInterface = Server{}

// NewHandler returns the HTTP handler for the API. sessions finds the user
// for each request's session cookie. Errors that happen outside the handlers
// still use the {"message": "..."} shape.
func NewHandler(si StrictServerInterface, sessions SessionFinder) http.Handler {
	h := Handler(NewStrictHandlerWithOptions(si, nil, StrictHTTPServerOptions{
		// The request body couldn't be read as JSON, so the handler never ran.
		RequestErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			writeError(w, http.StatusBadRequest, "The request body must be valid JSON.")
		},
		// A handler returned an error. Log it, but never send its details to
		// the client, since they could reveal internals such as database errors.
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, r *http.Request, err error) {
			logRequestError(r, err)
			writeError(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
		},
	}))
	return withSession(sessions, h)
}

func writeError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"message": message})
}

func logRequestError(r *http.Request, err error) {
	slog.Error("request failed", "method", r.Method, "path", r.URL.Path, "error", err)
}

// GetHealth reports that the API is running.
func (s Server) GetHealth(ctx context.Context, request GetHealthRequestObject) (GetHealthResponseObject, error) {
	return GetHealth200JSONResponse{Status: Ok}, nil
}

// RequestMagicLink emails a sign-in link if the email belongs to a user. The
// response is the same either way.
func (s Server) RequestMagicLink(ctx context.Context, request RequestMagicLinkRequestObject) (RequestMagicLinkResponseObject, error) {
	// The generated code rejects a missing body first; this is a safety net.
	if request.Body == nil {
		return RequestMagicLink400JSONResponse{Message: "Enter your email address."}, nil
	}

	email, err := users.NormalizeEmail(request.Body.Email)
	if err != nil {
		return RequestMagicLink400JSONResponse{Message: "Enter a valid email address."}, nil
	}

	if err := s.Auth.RequestMagicLink(ctx, email); err != nil {
		return nil, err
	}
	return RequestMagicLink202Response{}, nil
}

// SignIn uses up the token from a sign-in link and sets the session cookie.
func (s Server) SignIn(ctx context.Context, request SignInRequestObject) (SignInResponseObject, error) {
	invalid := SignIn400JSONResponse{Message: "This sign-in link is invalid or has expired. Request a new one."}
	if request.Body == nil || request.Body.Token == "" || len(request.Body.Token) > 100 {
		return invalid, nil
	}

	token, expires, err := s.Auth.SignIn(ctx, request.Body.Token)
	if errors.Is(err, auth.ErrInvalidLink) {
		return invalid, nil
	}
	if err != nil {
		return nil, err
	}

	cookie := sessionCookie(token, expires, s.SecureCookies).String()
	return SignIn204Response{Headers: SignIn204ResponseHeaders{SetCookie: &cookie}}, nil
}

// SignOut ends the current session, if there is one, and clears the cookie.
func (s Server) SignOut(ctx context.Context, request SignOutRequestObject) (SignOutResponseObject, error) {
	if session, ok := sessionFromContext(ctx); ok {
		if err := s.Auth.SignOut(ctx, session.token); err != nil {
			return nil, err
		}
	}

	cookie := clearedSessionCookie(s.SecureCookies).String()
	return SignOut204Response{Headers: SignOut204ResponseHeaders{SetCookie: &cookie}}, nil
}

// GetMe returns the signed-in user.
func (s Server) GetMe(ctx context.Context, request GetMeRequestObject) (GetMeResponseObject, error) {
	session, ok := sessionFromContext(ctx)
	if !ok {
		return GetMe401JSONResponse{Message: "Sign in to continue."}, nil
	}
	return GetMe200JSONResponse{Email: session.user.Email, Role: MeRole(session.user.Role)}, nil
}
