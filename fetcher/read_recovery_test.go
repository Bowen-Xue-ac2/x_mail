package fetcher

import (
	"errors"
	"fmt"
	"io"
	"syscall"
	"testing"
)

func TestMailReadRecovery(t *testing.T) {
	for _, tc := range []struct {
		err   error
		calls int
		kind  string
	}{
		{fmt.Errorf("test: %w", syscall.ECONNRESET), 2, "connection closed"},
		{io.EOF, 2, "connection closed"},
		{errors.New("authentication error: imap: NO too many simultaneous connections"), 1, "server limit"},
		{errors.New("no password available for not-to-be-shown"), 1, "sign-in"},
		{errors.New("no message or body structure found"), 1, "message moved or missing"},
	} {
		calls := 0
		b, _, _, err := readBodyOnceMore(func() (string, string, []Attachment, error) {
			calls++
			if calls == 1 {
				return "partial", "", nil, tc.err
			}
			return "success", "text/plain", nil, nil
		})
		if calls != tc.calls || ReadErrorKind(tc.err) != tc.kind || calls == 2 && (err != nil || b != "success") || calls == 1 && err == nil {
			t.Errorf("%s: calls=%d, status=%v", tc.kind, calls, err)
		}
	}
}
