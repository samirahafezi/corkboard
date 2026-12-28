package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/dbtest"
	"github.com/samirahafezi/corkboard/api/internal/ratelimit"
	"github.com/samirahafezi/corkboard/api/internal/users"
)

var allRoles = []string{users.RoleStudent, users.RoleStaff, users.RoleAdmin}

// roleSessions is a SessionFinder where the session token is the role's
// name: a "student" cookie signs in as a student, and so on.
type roleSessions struct{}

func (roleSessions) UserForSession(_ context.Context, token string) (db.User, error) {
	if !users.ValidRole(token) {
		return db.User{}, auth.ErrNoSession
	}
	return db.User{ID: 1, Email: token + "@school.org", Role: token}, nil
}

// addSessionCookie sends a session cookie with a request, as a browser would.
func addSessionCookie(req *http.Request, token string) {
	// G124 is about cookies a server sets. Secure, HttpOnly, and SameSite
	// aren't sent with a request.
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: token}) //nolint:gosec // G124: request cookie.
}

// pathParam matches a path parameter such as {id}.
var pathParam = regexp.MustCompile(`\{[^}]+\}`)

// TestEveryOperationEnforcesItsAccessRule goes through every operation in
// the spec, so new endpoints are covered without new tests: signed-out
// requests get 401 unless the operation is public, and signed-in users get
// 403 unless their role is allowed.
func TestEveryOperationEnforcesItsAccessRule(t *testing.T) {
	t.Parallel()
	spec, err := GetSwagger()
	if err != nil {
		t.Fatalf("GetSwagger: %v", err)
	}
	rules, err := loadAccessRules(spec)
	if err != nil {
		t.Fatalf("loadAccessRules: %v", err)
	}
	handler := newTestHandler(t, Server{Queries: db.New(dbtest.NewPool(t))}, roleSessions{})

	// send makes a request with no body, which is enough to see whether
	// access is checked: a request that gets past it is rejected later, for
	// its missing body, with a different status.
	send := func(pattern, cookie string) *httptest.ResponseRecorder {
		method, path, _ := strings.Cut(pattern, " ")
		req := httptest.NewRequest(method, pathParam.ReplaceAllString(path, "1"), nil)
		if cookie != "" {
			addSessionCookie(req, cookie)
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	limited := 0
	for pattern, rule := range rules {
		t.Run(pattern, func(t *testing.T) {
			signedOut := send(pattern, "")
			if rule.public {
				if signedOut.Code == http.StatusUnauthorized || signedOut.Code == http.StatusForbidden {
					t.Errorf("public, but signed out got %d", signedOut.Code)
				}
				return
			}
			if signedOut.Code != http.StatusUnauthorized {
				t.Errorf("signed out: status %d, want 401", signedOut.Code)
			}
			wantErrorBody(t, signedOut, "Sign in to continue.")

			for _, role := range allRoles {
				rec := send(pattern, role)
				allowed := len(rule.roles) == 0 || slices.Contains(rule.roles, role)
				switch {
				case allowed && (rec.Code == http.StatusUnauthorized || rec.Code == http.StatusForbidden):
					t.Errorf("%s is allowed, but got %d", role, rec.Code)
				case !allowed && rec.Code != http.StatusForbidden:
					t.Errorf("%s is not allowed: status %d, want 403", role, rec.Code)
				case !allowed:
					wantErrorBody(t, rec, "You don't have access to this.")
				}
			}
		})
		if len(rule.roles) > 0 {
			limited++
		}
	}

	if limited == 0 {
		t.Error("no operation limits roles, so the 403 checks above never ran")
	}
}

func wantErrorBody(t *testing.T, rec *httptest.ResponseRecorder, want string) {
	t.Helper()
	var got Error
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Errorf("body %q is not an error message: %v", rec.Body.String(), err)
		return
	}
	if got.Message != want {
		t.Errorf("message = %q, want %q", got.Message, want)
	}
}

func TestRouteWithoutARuleRequiresSignIn(t *testing.T) {
	t.Parallel()
	mux := http.NewServeMux()
	mux.Handle("GET /not-in-spec", requireAccess(accessRules{})(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})))

	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/not-in-spec", nil))

	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status %d, want 401", rec.Code)
	}
}

func TestLoadAccessRules(t *testing.T) {
	t.Parallel()

	// specWith returns a minimal spec whose one operation has the given lines.
	specWith := func(t *testing.T, opLines string) *openapi3.T {
		t.Helper()
		yaml := `
openapi: 3.0.3
info: {title: test, version: "1"}
security:
  - sessionCookie: []
paths:
  /things:
    post:
      operationId: makeThing
` + opLines + `
      responses:
        "204": {description: done}
components:
  securitySchemes:
    sessionCookie: {type: apiKey, in: cookie, name: session}
`
		spec, err := openapi3.NewLoader().LoadFromData([]byte(yaml))
		if err != nil {
			t.Fatalf("loading test spec: %v", err)
		}
		return spec
	}

	t.Run("reads public operations and roles", func(t *testing.T) {
		rules, err := loadAccessRules(specWith(t, "      x-allowed-roles: [staff, admin]"))
		if err != nil {
			t.Fatalf("loadAccessRules: %v", err)
		}
		rule := rules["POST /things"]
		if rule.public || !slices.Equal(rule.roles, []string{"staff", "admin"}) {
			t.Errorf("rule = %+v, want signed in with roles staff and admin", rule)
		}

		rules, err = loadAccessRules(specWith(t, "      security: []"))
		if err != nil {
			t.Fatalf("loadAccessRules: %v", err)
		}
		if !rules["POST /things"].public {
			t.Error("security: [] was not read as public")
		}
	})

	bad := []struct{ name, opLines string }{
		{name: "unknown role", opLines: "      x-allowed-roles: [club_lead]"},
		{name: "empty role list", opLines: "      x-allowed-roles: []"},
		{name: "not a list", opLines: "      x-allowed-roles: admin"},
		{name: "roles on a public operation", opLines: "      security: []\n      x-allowed-roles: [admin]"},
	}
	for _, tt := range bad {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := loadAccessRules(specWith(t, tt.opLines)); err == nil {
				t.Error("loadAccessRules succeeded, want an error so the server won't start")
			}
		})
	}
}

func TestCreateUser(t *testing.T) {
	t.Parallel()
	handler := newTestHandler(t, Server{Queries: db.New(dbtest.NewPool(t))}, roleSessions{})

	post := func(body string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/users", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		addSessionCookie(req, users.RoleAdmin)
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	rec := post(`{"email":" Sam@School.org ","role":"student"}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("status %d, want 201 (body %s)", rec.Code, rec.Body.String())
	}
	var created User
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
		t.Fatalf("decoding body: %v", err)
	}
	if created.Id == 0 || created.Email != "sam@school.org" || created.Role != Student {
		t.Errorf("created %+v, want a new student sam@school.org", created)
	}

	tests := []struct {
		name, body  string
		wantStatus  int
		wantMessage string
	}{
		{"existing email", `{"email":"SAM@school.org","role":"staff"}`, http.StatusConflict, "A user with that email address already exists."},
		{"unknown role", `{"email":"lead@school.org","role":"club_lead"}`, http.StatusBadRequest, "Choose a role: student, staff, or admin."},
		{"invalid email", `{"email":"lead@school","role":"student"}`, http.StatusBadRequest, "Enter a valid email address."},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := post(tt.body)
			if rec.Code != tt.wantStatus {
				t.Errorf("status %d, want %d", rec.Code, tt.wantStatus)
			}
			wantErrorBody(t, rec, tt.wantMessage)
		})
	}
}

func TestMagicLinkRequestsAreLimitedPerIP(t *testing.T) {
	t.Parallel()
	limiter := ratelimit.New(2, time.Minute, time.Now)
	handler, err := NewHandler(Server{}, Options{Sessions: noSessions{}, MagicLinkLimiter: limiter})
	if err != nil {
		t.Fatalf("NewHandler: %v", err)
	}

	send := func(method, path, ip string) *httptest.ResponseRecorder {
		// An invalid email is rejected before reaching the auth service, so
		// these requests need no database. They still count toward the limit.
		req := httptest.NewRequest(method, path, strings.NewReader(`{"email":"x"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = ip + ":1234"
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		return rec
	}

	for range 2 {
		if rec := send(http.MethodPost, "/auth/magic-link", "192.0.2.1"); rec.Code != http.StatusBadRequest {
			t.Fatalf("status %d before the limit, want 400 for the invalid email", rec.Code)
		}
	}

	rec := send(http.MethodPost, "/auth/magic-link", "192.0.2.1")
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("status %d over the limit, want 429", rec.Code)
	}
	wantErrorBody(t, rec, "Too many sign-in requests. Try again in a few minutes.")
	if s, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || s < 1 || s > 60 {
		t.Errorf("Retry-After = %q, want 1 to 60 seconds", rec.Header().Get("Retry-After"))
	}

	if rec := send(http.MethodPost, "/auth/magic-link", "192.0.2.2"); rec.Code == http.StatusTooManyRequests {
		t.Error("another IP address was limited too")
	}
	if rec := send(http.MethodGet, "/health", "192.0.2.1"); rec.Code != http.StatusOK {
		t.Errorf("GET /health from the limited IP: status %d, want 200", rec.Code)
	}
}

func TestNewHandlerRequiresItsOptions(t *testing.T) {
	t.Parallel()
	if _, err := NewHandler(Server{}, Options{Sessions: noSessions{}}); err == nil {
		t.Error("NewHandler without a limiter succeeded, want an error")
	}
	if _, err := NewHandler(Server{}, Options{MagicLinkLimiter: ratelimit.New(1, time.Minute, time.Now)}); err == nil {
		t.Error("NewHandler without sessions succeeded, want an error")
	}
}
