package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net"
	"net/http"
	"strconv"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/ratelimit"
	"github.com/samirahafezi/corkboard/api/internal/users"
)

// Server implements the handlers defined by the OpenAPI contract.
type Server struct {
	Auth    *auth.Service
	Queries *db.Queries
	// SecureCookies sets the Secure flag on the session cookie, so browsers
	// only send it over HTTPS. It is off only for local development over HTTP.
	SecureCookies bool
}

var _ StrictServerInterface = Server{}

// Options holds what NewHandler needs besides the handlers. Both are required.
type Options struct {
	// Sessions finds the user for each request's session cookie.
	Sessions SessionFinder
	// MagicLinkLimiter limits sign-in link requests per IP address.
	MagicLinkLimiter *ratelimit.Limiter
}

// magicLinkPattern is the route that MagicLinkLimiter applies to.
const magicLinkPattern = "POST /auth/magic-link"

// NewHandler returns the HTTP handler for the API. Before a handler runs,
// requests pass through, in order: the session lookup, routing, the
// access rules from the spec, and the rate limit. Errors that happen outside
// the handlers still use the {"message": "..."} shape.
func NewHandler(si StrictServerInterface, opts Options) (http.Handler, error) {
	if opts.Sessions == nil || opts.MagicLinkLimiter == nil {
		return nil, errors.New("api.NewHandler: Sessions and MagicLinkLimiter are required")
	}

	spec, err := GetSwagger()
	if err != nil {
		return nil, fmt.Errorf("loading the embedded OpenAPI spec: %w", err)
	}
	rules, err := loadAccessRules(spec)
	if err != nil {
		return nil, fmt.Errorf("reading access rules from the spec: %w", err)
	}

	strict := NewStrictHandlerWithOptions(si, nil, StrictHTTPServerOptions{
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
	})
	h := HandlerWithOptions(strict, StdHTTPServerOptions{
		// The generated code applies these in order, so the last one runs
		// first: access is checked before anything is counted.
		Middlewares: []MiddlewareFunc{
			limitByIP(opts.MagicLinkLimiter, magicLinkPattern),
			requireAccess(rules),
		},
	})
	return withSession(opts.Sessions, h), nil
}

// limitByIP refuses requests to the route pattern once an IP address goes
// over the limiter's limit.
//
// It uses the connection's address. Behind a proxy, every request comes from
// the proxy, so this must read the forwarded client address once the app is
// deployed. See DECISIONS.md.
func limitByIP(l *ratelimit.Limiter, pattern string) MiddlewareFunc {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Pattern != pattern {
				next.ServeHTTP(w, r)
				return
			}

			ip, _, err := net.SplitHostPort(r.RemoteAddr)
			if err != nil {
				ip = r.RemoteAddr
			}
			if ok, retryAfter := l.Allow(ip); !ok {
				w.Header().Set("Retry-After", strconv.Itoa(int(math.Ceil(retryAfter.Seconds()))))
				writeError(w, http.StatusTooManyRequests, "Too many sign-in requests. Try again in a few minutes.")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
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
		// requireAccess stops signed-out requests first; this is a safety net.
		return GetMe401JSONResponse{UnauthorizedJSONResponse{Message: "Sign in to continue."}}, nil
	}
	return GetMe200JSONResponse{Email: session.user.Email, Role: Role(session.user.Role)}, nil
}

// CreateUser adds a user. The spec limits it to admins, and requireAccess
// enforces that before this runs.
func (s Server) CreateUser(ctx context.Context, request CreateUserRequestObject) (CreateUserResponseObject, error) {
	if request.Body == nil {
		return CreateUser400JSONResponse{Message: "Enter an email address and a role."}, nil
	}

	user, err := users.CreateUser(ctx, s.Queries, request.Body.Email, string(request.Body.Role))
	switch {
	case errors.Is(err, users.ErrInvalidEmail):
		return CreateUser400JSONResponse{Message: "Enter a valid email address."}, nil
	case errors.Is(err, users.ErrInvalidRole):
		return CreateUser400JSONResponse{Message: "Choose a role: student, staff, or admin."}, nil
	case errors.Is(err, users.ErrUserExists):
		return CreateUser409JSONResponse{Message: "A user with that email address already exists."}, nil
	case err != nil:
		return nil, err
	}

	return CreateUser201JSONResponse{Id: user.ID, Email: user.Email, Role: Role(user.Role)}, nil
}
