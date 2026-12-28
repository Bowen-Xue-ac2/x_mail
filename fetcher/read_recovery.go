package fetcher

import (
	"context"
	"errors"
	"io"
	"net"
	"strings"
	"syscall"
	"time"
)

// Keep provider strings, which can include addresses and server details,
// out of both error notices and diagnostic counters.
func ReadErrorKind(err error) string {
	if err == nil {
		return ""
	}
	s := strings.ToLower(err.Error())
	switch {
	case strings.Contains(s, "too many"), strings.Contains(s, "rate limit"), strings.Contains(s, "throttl"), strings.Contains(s, "over quota"):
		return "server limit"
	case strings.Contains(s, "login failed"), strings.Contains(s, "authenticationfailed"), strings.Contains(s, "invalid credentials"), strings.Contains(s, "no password"), strings.Contains(s, "keyring"), strings.Contains(s, "oauth2:"):
		return "sign-in"
	case strings.Contains(s, "no message or body structure"), strings.Contains(s, "no such message"), strings.Contains(s, "message not found"):
		return "message moved or missing"
	case strings.Contains(s, "x509:"), strings.Contains(s, "certificate"):
		return "TLS certificate"
	case errors.Is(err, context.Canceled):
		return "cancelled"
	}
	var op net.Error
	if errors.Is(err, context.DeadlineExceeded) || (errors.As(err, &op) && op.Timeout()) {
		return "network timeout"
	}
	switch {
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed), errors.Is(err, syscall.ECONNRESET), errors.Is(err, syscall.ECONNABORTED), errors.Is(err, syscall.EPIPE),
		strings.Contains(s, "connection reset"), strings.Contains(s, "forcibly closed"), strings.Contains(s, "closed network connection"), strings.Contains(s, "connection closed"), strings.Contains(s, "broken pipe"), strings.HasSuffix(s, ": eof"):
		return "connection closed"
	case strings.Contains(s, "authentication"), strings.Contains(s, "login"):
		return "sign-in"
	case strings.Contains(s, "no such host"), strings.Contains(s, "dial tcp"):
		return "network unavailable"
	case strings.Contains(s, "parse"), strings.Contains(s, "decode"):
		return "message format"
	}
	return "mail server"
}

func retryRead(err error) bool {
	switch ReadErrorKind(err) {
	case "connection closed", "network timeout":
		return true
	}
	return false
}

// One new connection for a dropped read. Never retry logins rejected by
// the provider, quota failures, mailbox mutations or SMTP submissions.
func readBodyOnceMore(read func() (string, string, []Attachment, error)) (string, string, []Attachment, error) {
	body, kind, attachments, err := read()
	if retryRead(err) {
		time.Sleep(180 * time.Millisecond)
		return read()
	}
	return body, kind, attachments, err
}
