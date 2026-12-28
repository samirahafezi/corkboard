// Package email sends email. For now the only sender writes messages to the
// log, which is enough for local development. A Resend sender comes when the
// app is shared.
package email

import (
	"context"
	"log/slog"
)

// Message is a plain-text email.
type Message struct {
	To      string
	Subject string
	Text    string
}

// Sender sends a message. Code that sends email depends on this interface,
// so tests and local development can swap in a sender that sends nothing.
type Sender interface {
	Send(ctx context.Context, msg Message) error
}

// LogSender writes each message to the log instead of sending it. It is for
// local development only, because the log would then hold sign-in links.
type LogSender struct{}

// Send logs the message.
func (LogSender) Send(ctx context.Context, msg Message) error {
	slog.InfoContext(ctx, "email (not sent, logged for local development)",
		"to", msg.To, "subject", msg.Subject, "text", msg.Text)
	return nil
}
