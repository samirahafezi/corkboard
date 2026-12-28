package auth_test

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/samirahafezi/corkboard/api/internal/auth"
	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/dbtest"
	"github.com/samirahafezi/corkboard/api/internal/email"
)

func TestMain(m *testing.M) { dbtest.Main(m) }

const appURL = "http://localhost:5173"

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

// clock is a settable clock, so tests can move time forward.
type clock struct{ now time.Time }

func (c *clock) Now() time.Time          { return c.now }
func (c *clock) Advance(d time.Duration) { c.now = c.now.Add(d) }

type fixture struct {
	svc    *auth.Service
	outbox *outbox
	clock  *clock
	user   db.User
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	pool := dbtest.NewPool(t)
	user, err := db.New(pool).CreateUser(context.Background(), db.CreateUserParams{Email: "sam@school.org", Role: "student"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	f := fixture{
		outbox: &outbox{},
		clock:  &clock{now: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)},
		user:   user,
	}
	f.svc = &auth.Service{Pool: pool, Sender: f.outbox, Now: f.clock.Now, AppURL: appURL}
	return f
}

// requestLink requests a sign-in link for the fixture's user and returns
// the token from the email.
func (f fixture) requestLink(t *testing.T) string {
	t.Helper()
	if err := f.svc.RequestMagicLink(context.Background(), f.user.Email); err != nil {
		t.Fatalf("RequestMagicLink: %v", err)
	}
	if len(f.outbox.messages) == 0 {
		t.Fatal("no email was sent")
	}
	msg := f.outbox.messages[len(f.outbox.messages)-1]

	prefix := appURL + "/sign-in#token="
	_, rest, found := strings.Cut(msg.Text, prefix)
	if !found {
		t.Fatalf("email has no link starting with %s:\n%s", prefix, msg.Text)
	}
	token, _, _ := strings.Cut(rest, "\n")
	return token
}

func TestRequestMagicLinkEmailsTheUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	token := f.requestLink(t)

	msg := f.outbox.messages[0]
	if msg.To != "sam@school.org" {
		t.Errorf("email sent to %q, want sam@school.org", msg.To)
	}
	if len(token) != 43 {
		t.Errorf("token %q has %d characters, want 43 (32 bytes in base64)", token, len(token))
	}
}

func TestRequestMagicLinkForUnknownEmailSendsNothing(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	if err := f.svc.RequestMagicLink(context.Background(), "nobody@school.org"); err != nil {
		t.Fatalf("RequestMagicLink returned %v, want nil so callers can't tell the email is unknown", err)
	}
	if n := len(f.outbox.messages); n != 0 {
		t.Errorf("%d emails sent, want 0", n)
	}
}

func TestSignInStartsASession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	token := f.requestLink(t)

	session, expires, err := f.svc.SignIn(ctx, token)
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}
	if want := f.clock.now.Add(auth.SessionTTL); !expires.Equal(want) {
		t.Errorf("session expires %v, want %v", expires, want)
	}

	user, err := f.svc.UserForSession(ctx, session)
	if err != nil {
		t.Fatalf("UserForSession: %v", err)
	}
	if user.ID != f.user.ID {
		t.Errorf("session belongs to user %d, want %d", user.ID, f.user.ID)
	}
}

func TestSignInRejectsBadLinks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// prepare returns the token to sign in with, after any setup.
		prepare func(t *testing.T, f fixture) string
	}{
		{
			name:    "unknown token",
			prepare: func(*testing.T, fixture) string { return "not-a-real-token" },
		},
		{
			name: "already used",
			prepare: func(t *testing.T, f fixture) string {
				token := f.requestLink(t)
				if _, _, err := f.svc.SignIn(context.Background(), token); err != nil {
					t.Fatalf("first SignIn: %v", err)
				}
				return token
			},
		},
		{
			name: "expired",
			prepare: func(t *testing.T, f fixture) string {
				token := f.requestLink(t)
				f.clock.Advance(auth.LinkTTL)
				return token
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			token := tt.prepare(t, f)

			_, _, err := f.svc.SignIn(context.Background(), token)
			if !errors.Is(err, auth.ErrInvalidLink) {
				t.Errorf("SignIn error = %v, want ErrInvalidLink", err)
			}
		})
	}
}

func TestSignInJustBeforeLinkExpires(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	token := f.requestLink(t)
	f.clock.Advance(auth.LinkTTL - time.Second)

	if _, _, err := f.svc.SignIn(context.Background(), token); err != nil {
		t.Errorf("SignIn a second before the link expires: %v", err)
	}
}

func TestSessionExpires(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	session, _, err := f.svc.SignIn(ctx, f.requestLink(t))
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	f.clock.Advance(auth.SessionTTL - time.Second)
	if _, err := f.svc.UserForSession(ctx, session); err != nil {
		t.Errorf("a second before expiry: %v, want the session to still work", err)
	}

	f.clock.Advance(time.Second)
	if _, err := f.svc.UserForSession(ctx, session); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("at expiry: error = %v, want ErrNoSession", err)
	}
}

func TestSignOutEndsTheSession(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)
	session, _, err := f.svc.SignIn(ctx, f.requestLink(t))
	if err != nil {
		t.Fatalf("SignIn: %v", err)
	}

	if err := f.svc.SignOut(ctx, session); err != nil {
		t.Fatalf("SignOut: %v", err)
	}
	if _, err := f.svc.UserForSession(ctx, session); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("after sign-out: error = %v, want ErrNoSession", err)
	}
	if err := f.svc.SignOut(ctx, session); err != nil {
		t.Errorf("signing out twice: %v, want nil", err)
	}
}

func TestUnknownSession(t *testing.T) {
	t.Parallel()
	f := newFixture(t)

	if _, err := f.svc.UserForSession(context.Background(), "not-a-real-session"); !errors.Is(err, auth.ErrNoSession) {
		t.Errorf("error = %v, want ErrNoSession", err)
	}
}

func TestRequestMagicLinkLimitsActiveLinks(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	f := newFixture(t)

	for range auth.MaxActiveLinks + 1 {
		if err := f.svc.RequestMagicLink(ctx, f.user.Email); err != nil {
			t.Fatalf("RequestMagicLink: %v", err)
		}
	}
	if n := len(f.outbox.messages); n != auth.MaxActiveLinks {
		t.Fatalf("%d emails sent, want %d", n, auth.MaxActiveLinks)
	}

	// Once the earlier links expire, a new one can be sent.
	f.clock.Advance(auth.LinkTTL)
	if err := f.svc.RequestMagicLink(ctx, f.user.Email); err != nil {
		t.Fatalf("RequestMagicLink: %v", err)
	}
	if n := len(f.outbox.messages); n != auth.MaxActiveLinks+1 {
		t.Errorf("%d emails sent after the links expired, want %d", n, auth.MaxActiveLinks+1)
	}
}
