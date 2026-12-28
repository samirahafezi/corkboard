package api

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/dbtest"
	"github.com/samirahafezi/corkboard/api/internal/email"
)

const testAppURL = "http://localhost:5173"

// outbox is an email.Sender that keeps messages instead of sending them.
type outbox struct {
	mu       sync.Mutex
	messages []email.Message
}

func (o *outbox) Send(_ context.Context, msg email.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.messages = append(o.messages, msg)
	return nil
}

// lastToken returns the token from the most recent sign-in email.
func (o *outbox) lastToken(t *testing.T) string {
	t.Helper()
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.messages) == 0 {
		t.Fatal("no email was sent")
	}
	_, rest, found := strings.Cut(o.messages[len(o.messages)-1].Text, testAppURL+"/sign-in#token=")
	if !found {
		t.Fatal("the email has no sign-in link")
	}
	token, _, _ := strings.Cut(rest, "\n")
	return token
}

// signInFixture runs the API, backed by a real database, as a test server.
type signInFixture struct {
	server *httptest.Server
	client *http.Client // keeps cookies between requests, like a browser
	outbox *outbox

	// The server reads the clock from its own goroutines, so changes to it
	// need a lock to be safe under -race.
	mu  sync.Mutex
	now time.Time
}

func (f *signInFixture) clock() time.Time {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now
}

func (f *signInFixture) advance(d time.Duration) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.now = f.now.Add(d)
}

func newSignInFixture(t *testing.T) *signInFixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	if _, err := db.New(pool).CreateUser(context.Background(), db.CreateUserParams{Email: "sam@school.org", Role: "student"}); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	f := &signInFixture{outbox: &outbox{}, now: time.Now()}
	svc := &auth.Service{Pool: pool, Sender: f.outbox, Now: f.clock, AppURL: testAppURL}
	f.server = httptest.NewServer(newTestHandler(t, Server{Auth: svc, Queries: db.New(pool)}, svc))
	t.Cleanup(f.server.Close)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("cookiejar.New: %v", err)
	}
	f.client = &http.Client{Jar: jar}
	return f
}

// do sends a request with an optional JSON body and returns the status and
// response body.
func (f *signInFixture) do(t *testing.T, method, path, body string) (*http.Response, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, f.server.URL+path, r)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := f.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("reading body: %v", err)
	}
	return resp, string(b)
}

// signIn requests a link for sam@school.org and uses it.
func (f *signInFixture) signIn(t *testing.T) *http.Response {
	t.Helper()
	if resp, body := f.do(t, http.MethodPost, "/auth/magic-link", `{"email":"Sam@School.org"}`); resp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /auth/magic-link: status %d, body %s", resp.StatusCode, body)
	}
	token := f.outbox.lastToken(t)
	resp, body := f.do(t, http.MethodPost, "/auth/sign-in", `{"token":"`+token+`"}`)
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /auth/sign-in: status %d, body %s", resp.StatusCode, body)
	}
	return resp
}

func TestSignInFlow(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)

	if resp, _ := f.do(t, http.MethodGet, "/me", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /me before signing in: status %d, want 401", resp.StatusCode)
	}

	f.signIn(t)

	resp, body := f.do(t, http.MethodGet, "/me", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET /me after signing in: status %d, body %s", resp.StatusCode, body)
	}
	var me Me
	if err := json.Unmarshal([]byte(body), &me); err != nil {
		t.Fatalf("decoding /me: %v", err)
	}
	if me.Email != "sam@school.org" || me.Role != Student {
		t.Errorf("/me = %+v, want sam@school.org, student", me)
	}

	if resp, _ := f.do(t, http.MethodPost, "/auth/sign-out", ""); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("POST /auth/sign-out: status %d, want 204", resp.StatusCode)
	}
	if resp, _ := f.do(t, http.MethodGet, "/me", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me after signing out: status %d, want 401", resp.StatusCode)
	}
}

func TestSignOutEndsTheSessionOnTheServer(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	f.signIn(t)
	serverURL, err := url.Parse(f.server.URL)
	if err != nil {
		t.Fatalf("parsing server URL: %v", err)
	}
	cookies := f.client.Jar.Cookies(serverURL)
	if len(cookies) == 0 {
		t.Fatal("no session cookie after signing in")
	}

	f.do(t, http.MethodPost, "/auth/sign-out", "")

	// Someone who copied the cookie before sign-out can't use it after.
	req, err := http.NewRequest(http.MethodGet, f.server.URL+"/me", nil)
	if err != nil {
		t.Fatalf("NewRequest: %v", err)
	}
	for _, c := range cookies {
		req.AddCookie(c)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("GET /me: %v", err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me with the old cookie: status %d, want 401", resp.StatusCode)
	}
}

func TestSignInRejectsBadTokens(t *testing.T) {
	t.Parallel()

	tests := []struct{ name, body string }{
		{name: "unknown token", body: `{"token":"not-a-real-token"}`},
		{name: "empty token", body: `{"token":""}`},
		{name: "token too long", body: `{"token":"` + strings.Repeat("a", 101) + `"}`},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newSignInFixture(t)

			resp, body := f.do(t, http.MethodPost, "/auth/sign-in", tt.body)

			if resp.StatusCode != http.StatusBadRequest {
				t.Errorf("status %d, want 400", resp.StatusCode)
			}
			if !strings.Contains(body, "invalid or has expired") {
				t.Errorf("body %s, want the invalid-link message", body)
			}
			if c := resp.Header.Get("Set-Cookie"); c != "" {
				t.Errorf("set a cookie on failure: %s", c)
			}
		})
	}
}

func TestMagicLinkResponseIsTheSameForUnknownEmails(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)

	known, knownBody := f.do(t, http.MethodPost, "/auth/magic-link", `{"email":"sam@school.org"}`)
	unknown, unknownBody := f.do(t, http.MethodPost, "/auth/magic-link", `{"email":"nobody@school.org"}`)

	if known.StatusCode != http.StatusAccepted || unknown.StatusCode != http.StatusAccepted {
		t.Errorf("statuses %d and %d, want 202 for both", known.StatusCode, unknown.StatusCode)
	}
	if knownBody != unknownBody {
		t.Errorf("bodies differ: %q and %q", knownBody, unknownBody)
	}
	if n := len(f.outbox.messages); n != 1 {
		t.Errorf("%d emails sent, want 1", n)
	}
}

func TestExpiredSessionIsSignedOut(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)
	f.signIn(t)

	f.advance(auth.SessionTTL)

	if resp, _ := f.do(t, http.MethodGet, "/me", ""); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("GET /me after the session expired: status %d, want 401", resp.StatusCode)
	}
}

func TestSessionCookieAttributes(t *testing.T) {
	expires := time.Date(2026, 12, 31, 9, 0, 0, 0, time.UTC)

	for _, secure := range []bool{false, true} {
		c := sessionCookie("abc", expires, secure)
		if c.Name != "session" || c.Value != "abc" || c.Path != "/" {
			t.Errorf("cookie = %+v, want session=abc on path /", c)
		}
		if !c.HttpOnly {
			t.Error("cookie is not HttpOnly")
		}
		if c.SameSite != http.SameSiteLaxMode {
			t.Errorf("SameSite = %v, want Lax", c.SameSite)
		}
		if c.Secure != secure {
			t.Errorf("Secure = %v, want %v", c.Secure, secure)
		}
		if !c.Expires.Equal(expires) {
			t.Errorf("Expires = %v, want %v", c.Expires, expires)
		}
	}

	cleared := clearedSessionCookie(true)
	if cleared.MaxAge >= 0 || cleared.Value != "" || !cleared.HttpOnly || !cleared.Secure {
		t.Errorf("cleared cookie = %+v, want an empty, HttpOnly, Secure cookie with MaxAge < 0", cleared)
	}
}

func TestSignInSetsTheSessionCookie(t *testing.T) {
	t.Parallel()
	f := newSignInFixture(t)

	resp := f.signIn(t)

	header := resp.Header.Get("Set-Cookie")
	for _, want := range []string{"session=", "Path=/", "HttpOnly", "SameSite=Lax", "Expires="} {
		if !strings.Contains(header, want) {
			t.Errorf("Set-Cookie %q is missing %q", header, want)
		}
	}
}
