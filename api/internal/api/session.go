package api

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
)

// sessionCookieName matches the sessionCookie security scheme in the spec.
const sessionCookieName = "session"

// SessionFinder finds the user for a session token. *auth.Service is the
// real one; tests that don't need a database can use a stand-in.
type SessionFinder interface {
	UserForSession(ctx context.Context, sessionToken string) (db.User, error)
}

// session is the signed-in user for a request, stored in its context.
type session struct {
	user  db.User
	token string
}

// sessionKey is the context key for the session. Using an unexported type
// means no other package can read or overwrite the value by accident.
type sessionKey struct{}

func sessionFromContext(ctx context.Context) (session, bool) {
	s, ok := ctx.Value(sessionKey{}).(session)
	return s, ok
}

// withSession looks up the session cookie on each request and, if it belongs
// to a valid session, adds the session to the request's context. Requests
// without a valid session carry on as signed out; each handler decides
// whether that's allowed.
func withSession(sessions SessionFinder, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cookie, err := r.Cookie(sessionCookieName)
		if err != nil || cookie.Value == "" {
			next.ServeHTTP(w, r)
			return
		}

		user, err := sessions.UserForSession(r.Context(), cookie.Value)
		if errors.Is(err, auth.ErrNoSession) {
			next.ServeHTTP(w, r)
			return
		}
		if err != nil {
			logRequestError(r, err)
			writeError(w, http.StatusInternalServerError, "Something went wrong. Please try again.")
			return
		}

		ctx := context.WithValue(r.Context(), sessionKey{}, session{user: user, token: cookie.Value})
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

// sessionCookie holds the session token. HttpOnly keeps it away from
// JavaScript. SameSite=Lax stops other sites from sending it with their
// requests, while still sending it when the user follows a link to the app.
//
// secure is false only when APP_URL is http, for local development, because
// some browsers won't keep a Secure cookie set over http://localhost.
func sessionCookie(token string, expires time.Time, secure bool) *http.Cookie {
	return &http.Cookie{ //nolint:gosec // G124: Secure is off only for local http; see above.
		Name:     sessionCookieName,
		Value:    token,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}

// clearedSessionCookie tells the browser to delete the session cookie.
func clearedSessionCookie(secure bool) *http.Cookie {
	c := sessionCookie("", time.Unix(0, 0), secure) //nolint:gosec // G124: see sessionCookie.
	c.MaxAge = -1
	return c
}
