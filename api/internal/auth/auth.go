// Package auth holds the sign-in rules: sending magic links, turning a link
// into a session, and finding the user for a session.
//
// Tokens for links and sessions are random, and only their SHA-256 hashes
// are stored. See DECISIONS.md.
package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/samirahafezi/corkboard/api/internal/db"
	"github.com/samirahafezi/corkboard/api/internal/email"
)

const (
	// LinkTTL is how long a sign-in link works.
	LinkTTL = 15 * time.Minute
	// SessionTTL is how long a session lasts before the user signs in again.
	SessionTTL = 30 * 24 * time.Hour

	// MaxActiveLinks is how many unexpired links one user can have. Further
	// requests send nothing, so no one can flood an inbox.
	MaxActiveLinks = 3

	// tokenBytes is the amount of randomness in each token: 256 bits.
	tokenBytes = 32
)

var (
	// ErrInvalidLink means a sign-in token is unknown, used, or expired.
	ErrInvalidLink = errors.New("sign-in link is invalid or expired")
	// ErrNoSession means a session token is unknown or expired.
	ErrNoSession = errors.New("no valid session")
)

// Service signs users in. Create one with its fields set; all are required.
type Service struct {
	Pool   *pgxpool.Pool
	Sender email.Sender
	// Now returns the current time. Tests replace it to check expiry.
	Now func() time.Time
	// AppURL is where the web app is served, such as http://localhost:5173.
	// Sign-in links point there.
	AppURL string
}

// RequestMagicLink emails a sign-in link to email, if it belongs to a user
// who has fewer than MaxActiveLinks unexpired links. It returns nil in every
// one of those cases, so callers can't reveal who has an account. email must
// already be normalized.
func (s *Service) RequestMagicLink(ctx context.Context, email string) error {
	q := db.New(s.Pool)

	user, err := q.GetUserByEmail(ctx, email)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("finding user: %w", err)
	}

	now := s.Now()
	active, err := q.CountActiveMagicLinkTokens(ctx, db.CountActiveMagicLinkTokensParams{UserID: user.ID, Now: now})
	if err != nil {
		return fmt.Errorf("counting sign-in links: %w", err)
	}
	if active >= MaxActiveLinks {
		// Log the user's ID rather than their email, to keep it out of logs.
		slog.InfoContext(ctx, "not sending sign-in link: too many active links", "user_id", user.ID)
		return nil
	}

	token, hash := newToken()
	err = q.CreateMagicLinkToken(ctx, db.CreateMagicLinkTokenParams{
		TokenHash: hash,
		UserID:    user.ID,
		ExpiresAt: now.Add(LinkTTL),
	})
	if err != nil {
		return fmt.Errorf("storing sign-in token: %w", err)
	}

	return s.Sender.Send(ctx, signInEmail(user.Email, s.signInURL(token)))
}

// SignIn uses up a sign-in token and starts a session. It returns the new
// session token and when it expires, or ErrInvalidLink.
func (s *Service) SignIn(ctx context.Context, linkToken string) (sessionToken string, expires time.Time, err error) {
	// Using the token and creating the session happen in one transaction,
	// so a failure can't use up the link without signing the user in.
	tx, err := s.Pool.Begin(ctx)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("starting transaction: %w", err)
	}
	// Rollback does nothing after a successful Commit.
	defer func() { _ = tx.Rollback(ctx) }()
	q := db.New(tx)

	now := s.Now()
	userID, err := q.UseMagicLinkToken(ctx, db.UseMagicLinkTokenParams{TokenHash: hashToken(linkToken), Now: now})
	if errors.Is(err, pgx.ErrNoRows) {
		return "", time.Time{}, ErrInvalidLink
	}
	if err != nil {
		return "", time.Time{}, fmt.Errorf("using sign-in token: %w", err)
	}

	sessionToken, hash := newToken()
	expires = now.Add(SessionTTL)
	err = q.CreateSession(ctx, db.CreateSessionParams{TokenHash: hash, UserID: userID, ExpiresAt: expires})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("creating session: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return "", time.Time{}, fmt.Errorf("committing sign-in: %w", err)
	}
	return sessionToken, expires, nil
}

// UserForSession returns the signed-in user for a session token, or
// ErrNoSession.
func (s *Service) UserForSession(ctx context.Context, sessionToken string) (db.User, error) {
	row, err := db.New(s.Pool).GetSessionUser(ctx, db.GetSessionUserParams{
		TokenHash: hashToken(sessionToken),
		Now:       s.Now(),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return db.User{}, ErrNoSession
	}
	if err != nil {
		return db.User{}, fmt.Errorf("finding session: %w", err)
	}
	return row.User, nil
}

// SignOut ends a session. Ending a session that doesn't exist is not an error.
func (s *Service) SignOut(ctx context.Context, sessionToken string) error {
	if err := db.New(s.Pool).DeleteSession(ctx, hashToken(sessionToken)); err != nil {
		return fmt.Errorf("deleting session: %w", err)
	}
	return nil
}

// signInURL puts the token after "#", so browsers never send it to a server
// and it stays out of server and proxy logs.
func (s *Service) signInURL(token string) string {
	return s.AppURL + "/sign-in#token=" + token
}

func signInEmail(to, link string) email.Message {
	return email.Message{
		To:      to,
		Subject: "Your Corkboard sign-in link",
		Text: fmt.Sprintf("Use this link to sign in to Corkboard. It works once, for %d minutes.\n\n%s\n\n"+
			"If you didn't ask to sign in, you can ignore this email.", int(LinkTTL.Minutes()), link),
	}
}

// newToken returns a new random token, for a link or a cookie, and the hash
// to store.
func newToken() (token string, hash []byte) {
	b := make([]byte, tokenBytes)
	// rand.Read never returns an error. It crashes the program if the
	// system's random source fails, rather than return weak randomness.
	_, _ = rand.Read(b)
	token = base64.RawURLEncoding.EncodeToString(b)
	return token, hashToken(token)
}

func hashToken(token string) []byte {
	h := sha256.Sum256([]byte(token))
	return h[:]
}
