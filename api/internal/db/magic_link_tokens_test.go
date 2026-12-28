package db_test

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/dbtest"
)

// tokenNow is the app clock's "now" in these tests. Passing a fixed time
// lets tests check expiry without waiting.
var tokenNow = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

const tokenTTL = 15 * time.Minute

// newTokenHash returns the SHA-256 hash of a new random token, the same kind
// of value the API will store.
func newTokenHash() []byte {
	hash := sha256.Sum256([]byte(rand.Text()))
	return hash[:]
}

// newUser creates a student and returns their ID.
func newUser(t *testing.T, q *db.Queries) int64 {
	t.Helper()
	user, err := q.CreateUser(context.Background(), db.CreateUserParams{Email: "sam@school.org", Role: "student"})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	return user.ID
}

// newToken stores a token for userID that expires tokenTTL after tokenNow,
// and returns its hash.
func newToken(t *testing.T, q *db.Queries, userID int64) []byte {
	t.Helper()
	hash := newTokenHash()
	err := q.CreateMagicLinkToken(context.Background(), db.CreateMagicLinkTokenParams{
		TokenHash: hash,
		UserID:    userID,
		ExpiresAt: tokenNow.Add(tokenTTL),
	})
	if err != nil {
		t.Fatalf("CreateMagicLinkToken: %v", err)
	}
	return hash
}

func TestUseMagicLinkTokenWorksOnce(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := db.New(dbtest.NewPool(t))
	userID := newUser(t, q)
	hash := newToken(t, q, userID)

	got, err := q.UseMagicLinkToken(ctx, db.UseMagicLinkTokenParams{TokenHash: hash, Now: tokenNow})
	if err != nil {
		t.Fatalf("first use: %v", err)
	}
	if got != userID {
		t.Errorf("first use returned user %d, want %d", got, userID)
	}

	_, err = q.UseMagicLinkToken(ctx, db.UseMagicLinkTokenParams{TokenHash: hash, Now: tokenNow})
	if !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("second use error = %v, want pgx.ErrNoRows", err)
	}
}

func TestUseMagicLinkTokenRejectsInvalidTokens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		unknown bool // use a hash that was never stored
		now     time.Time
	}{
		{name: "unknown token", unknown: true, now: tokenNow},
		{name: "expires exactly now", now: tokenNow.Add(tokenTTL)},
		{name: "already expired", now: tokenNow.Add(tokenTTL + time.Second)},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			q := db.New(dbtest.NewPool(t))
			hash := newToken(t, q, newUser(t, q))
			if tt.unknown {
				hash = newTokenHash()
			}

			_, err := q.UseMagicLinkToken(ctx, db.UseMagicLinkTokenParams{TokenHash: hash, Now: tt.now})
			if !errors.Is(err, pgx.ErrNoRows) {
				t.Errorf("error = %v, want pgx.ErrNoRows", err)
			}
		})
	}
}

// Many requests using the same token at once must not all succeed. Run with
// -race (make test-api does) so unsafe access to shared data also fails.
func TestUseMagicLinkTokenOnlyOnceConcurrently(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	q := db.New(dbtest.NewPool(t))
	hash := newToken(t, q, newUser(t, q))

	const attempts = 10
	var successes atomic.Int32
	var wg sync.WaitGroup
	for range attempts {
		wg.Go(func() {
			_, err := q.UseMagicLinkToken(ctx, db.UseMagicLinkTokenParams{TokenHash: hash, Now: tokenNow})
			switch {
			case err == nil:
				successes.Add(1)
			case !errors.Is(err, pgx.ErrNoRows):
				// t.Errorf is safe from other goroutines; t.Fatalf isn't.
				t.Errorf("unexpected error: %v", err)
			}
		})
	}
	wg.Wait()

	if got := successes.Load(); got != 1 {
		t.Errorf("%d of %d concurrent uses succeeded, want exactly 1", got, attempts)
	}
}

func TestCreateMagicLinkTokenRejectsInvalidTokens(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		hash     func(existing []byte) []byte
		userID   func(existing int64) int64
		wantCode string
	}{
		{
			name:     "hash is not 32 bytes",
			hash:     func([]byte) []byte { return newTokenHash()[:31] },
			userID:   func(id int64) int64 { return id },
			wantCode: checkViolation,
		},
		{
			name:     "duplicate hash",
			hash:     func(existing []byte) []byte { return existing },
			userID:   func(id int64) int64 { return id },
			wantCode: uniqueViolation,
		},
		{
			name:     "unknown user",
			hash:     func([]byte) []byte { return newTokenHash() },
			userID:   func(id int64) int64 { return id + 1000 },
			wantCode: foreignKeyViolation,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			ctx := context.Background()
			q := db.New(dbtest.NewPool(t))
			userID := newUser(t, q)
			existing := newToken(t, q, userID)

			err := q.CreateMagicLinkToken(ctx, db.CreateMagicLinkTokenParams{
				TokenHash: tt.hash(existing),
				UserID:    tt.userID(userID),
				ExpiresAt: tokenNow.Add(tokenTTL),
			})

			var pgErr *pgconn.PgError
			if !errors.As(err, &pgErr) {
				t.Fatalf("error = %v, want a Postgres error with code %s", err, tt.wantCode)
			}
			if pgErr.Code != tt.wantCode {
				t.Errorf("error code = %s (%s), want %s", pgErr.Code, pgErr.Message, tt.wantCode)
			}
		})
	}
}

func TestDeletingUserDeletesTheirTokens(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	pool := dbtest.NewPool(t)
	q := db.New(pool)
	userID := newUser(t, q)
	newToken(t, q, userID)

	// There's no DeleteUser query yet, so delete with SQL directly.
	if _, err := pool.Exec(ctx, "DELETE FROM users WHERE id = $1", userID); err != nil {
		t.Fatalf("deleting user: %v", err)
	}

	var remaining int
	if err := pool.QueryRow(ctx, "SELECT count(*) FROM magic_link_tokens WHERE user_id = $1", userID).Scan(&remaining); err != nil {
		t.Fatalf("counting tokens: %v", err)
	}
	if remaining != 0 {
		t.Errorf("%d tokens remain after deleting their user, want 0", remaining)
	}
}
