package fetcher

import (
	"bufio"
	"errors"
	"fmt"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

func TestCheckedMove(t *testing.T) {
	for _, tc := range []struct {
		name, caps string
		err        error
		ops        string
	}{
		{"native", " MOVE UIDPLUS", nil, "MOVE"},
		{"copy", " UIDPLUS", nil, "COPY STORE EXPUNGE"},
		{"no-capability", "", ErrNoSafeMove, ""},
		{"changed", " MOVE", ErrSelectionChanged, ""},
		{"validity", " UIDPLUS", ErrSelectionChanged, ""},
		{"missing", " UIDPLUS", ErrSelectionChanged, ""},
		{"failed-copy", " UIDPLUS", ErrCopyUnconfirmed, "COPY"},
		{"partial-copy", " UIDPLUS", ErrCopyUnconfirmed, "COPY"},
		{"bad-destination", " UIDPLUS", ErrCopyUnconfirmed, "COPY"},
		{"store-failed", " UIDPLUS", ErrMoveIncomplete, "COPY STORE"},
		{"expunge-failed", " UIDPLUS", ErrMoveIncomplete, "COPY STORE EXPUNGE"},
		{"lost-receipt", " MOVE", net.ErrClosed, "MOVE"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, peer := net.Pipe()
			defer peer.Close()
			_ = peer.SetDeadline(time.Now().Add(4 * time.Second))
			commands := make(chan string, 24)
			go func() {
				defer close(commands)
				defer peer.Close()
				fmt.Fprintf(peer, "* PREAUTH [CAPABILITY IMAP4rev1%s] test\r\n", tc.caps)
				scan := bufio.NewScanner(peer)
				for scan.Scan() {
					tag, line, _ := strings.Cut(scan.Text(), " ")
					commands <- line
					response := "OK done"
					switch {
					case strings.HasPrefix(line, "CAPABILITY"):
						fmt.Fprintf(peer, "* CAPABILITY IMAP4rev1%s\r\n", tc.caps)
					case strings.HasPrefix(line, "SELECT "):
						fmt.Fprint(peer, "* 3 EXISTS\r\n* OK [UIDVALIDITY 42] valid\r\n")
					case strings.HasPrefix(line, "UID FETCH "):
						for i, id := range []int{10, 12} {
							if id == 12 && tc.name == "missing" {
								continue
							}
							msg := id
							if tc.name == "changed" {
								msg++
							}
							fmt.Fprintf(peer, "* %d FETCH (UID %d ENVELOPE (NIL \"subject\" NIL NIL NIL NIL NIL NIL NIL \"<m%d@example.org>\"))\r\n", i+1, id, msg)
						}
					case strings.HasPrefix(line, "UID MOVE "):
						if tc.name == "lost-receipt" {
							return
						}
					case strings.HasPrefix(line, "UID COPY "):
						response = "OK [COPYUID 7 10,12 41:42] copied"
						switch tc.name {
						case "failed-copy":
							response = "NO refused"
						case "partial-copy":
							response = "OK [COPYUID 7 10 41] one"
						case "bad-destination":
							response = "OK [COPYUID 7 10,12 41] wrong"
						}
					case strings.HasPrefix(line, "UID STORE "):
						if tc.name == "store-failed" {
							response = "NO store"
						}
					case strings.HasPrefix(line, "UID EXPUNGE "):
						if tc.name == "expunge-failed" {
							response = "NO expunge"
						}
					default:
						response = "BAD unsupported"
					}
					fmt.Fprintf(peer, "%s %s\r\n", tag, response)
				}
			}()
			c := imapclient.New(client, nil)
			if err := c.WaitGreeting(); err != nil {
				t.Fatal(err)
			}
			expected := uint32(42)
			if tc.name == "validity" {
				expected++
			}
			want := map[uint32]Email{10: {UID: 10, MessageID: "m10@example.org"}, 12: {UID: 12, MessageID: "m12@example.org"}}
			err := moveCheckedUIDs(c, "INBOX", "Trash", expected, want, imap.UIDSetNum(10, 12))
			_ = c.Close()
			if tc.name == "lost-receipt" {
				if err == nil {
					t.Fatal("assumed success")
				}
			} else if !errors.Is(err, tc.err) {
				t.Fatalf("got %v want %v", err, tc.err)
			}
			var ops []string
			for line := range commands {
				fields := strings.Fields(line)
				if fields[0] == "CAPABILITY" || fields[0] == "SELECT" {
					continue
				}
				if len(fields) < 3 || fields[0] != "UID" || fields[2] != "10,12" {
					t.Fatal("untargeted action", line)
				}
				if fields[1] == "FETCH" {
					if strings.Contains(line, "BODY") {
						t.Fatal(line)
					}
					continue
				}
				if (fields[1] == "COPY" || fields[1] == "MOVE") && !strings.Contains(line, "Trash") {
					t.Fatal(line)
				}
				ops = append(ops, fields[1])
			}
			if !slices.Equal(ops, strings.Fields(tc.ops)) {
				t.Fatal("mutations", ops)
			}
		})
	}
}

func TestMoveSelectionBoundaries(t *testing.T) {
	a := &config.Account{ID: "a", Protocol: "maildir"}
	for _, list := range [][]Email{nil, {{AccountID: "b", UID: 7}}, {{AccountID: "a"}}, {{AccountID: "a", UID: 1}, {AccountID: "a", UID: 1}}} {
		if err := MoveSelection(a, "INBOX", "Trash", list, nil); !errors.Is(err, ErrSelectionChanged) {
			t.Fatal(err)
		}
	}
	if err := MoveSelection(a, "Trash", "trash", []Email{{AccountID: "a", UID: 7}}, nil); !errors.Is(err, ErrSelectionChanged) {
		t.Fatal(err)
	}
}
