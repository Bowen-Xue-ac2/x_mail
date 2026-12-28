package daemonclient

import (
	"errors"
	"testing"
)

func TestDaemonServiceNoMutationReplay(t *testing.T) {
	original := dialDaemonFunc
	t.Cleanup(func() { dialDaemonFunc = original })
	dials := 0
	dialDaemonFunc = func() (*Client, error) { dials++; return nil, errors.New("test dial") }
	for _, move := range []bool{true, false} {
		c, s := mockDaemon(t)
		svc := &daemonService{client: c}
		go func() {
			// Observe the request, then drop its response after the server
			// might have already committed it.
			_, _ = s.ReceiveMessage()
			s.Close()
		}()
		var err error
		if move {
			err = svc.MoveEmails("a", []uint32{1, 2}, "INBOX", "Bin")
		} else {
			_, err = svc.QueueEmail("a", []string{"someone@example.org"}, nil, nil, "s", "body", "", nil, nil, "", nil, false, false, false, false, 0, nil)
		}
		c.Close()
		if err == nil || dials != 0 {
			t.Fatal("write was retried", dials)
		}
	}
}
