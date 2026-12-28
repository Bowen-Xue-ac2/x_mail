package fetcher

import (
	"bufio"
	"fmt"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"net"
	"strings"
	"testing"
	"time"
)

// Exercise go-imap on a private pipe, not a provider or an account.
func TestUIDFlagScanWithoutCONDSTORE(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(fmt.Sprintf("countChanged=%v", changed), func(t *testing.T) {
			client, server := net.Pipe()
			defer server.Close()
			_ = server.SetDeadline(time.Now().Add(5 * time.Second))
			commands := make(chan string, 12)
			go func() {
				defer server.Close()
				_, _ = fmt.Fprintf(server, "* PREAUTH [CAPABILITY IMAP4rev1] test\r\n")
				scanner := bufio.NewScanner(server)
				for scanner.Scan() {
					line := scanner.Text()
					commands <- line
					f := strings.Fields(line)
					switch {
					case strings.Contains(line, "UID FETCH"):
						_, _ = fmt.Fprint(server, "* 1 FETCH (UID 10 FLAGS (\\Seen))\r\n* 2 FETCH (UID 12 FLAGS ())\r\n")
					case strings.Contains(line, "UID SEARCH"):
						_, _ = fmt.Fprint(server, "* SEARCH 10 12 13\r\n")
					case strings.Contains(line, "CAPABILITY"):
						_, _ = fmt.Fprint(server, "* CAPABILITY IMAP4rev1\r\n")
					default:
						return
					}
					_, _ = fmt.Fprintf(server, "%s OK done\r\n", f[0])
				}
			}()
			c := imapclient.New(client, nil)
			defer c.Close()
			if err := c.WaitGreeting(); err != nil {
				t.Fatal(err)
			}
			sel := &imap.SelectData{UIDValidity: 1, NumMessages: 2}
			if changed {
				sel.NumMessages++
			}
			present, flags, err := folderInventory(c, sel, 0, false)
			if err != nil {
				t.Fatal(err)
			}
			all := len(commands)
			var scans, searches int
			for range all {
				line := <-commands
				if strings.Contains(line, "UID FETCH") {
					scans++
					if !strings.Contains(line, "FLAGS") || strings.Contains(line, "CHANGEDSINCE") || strings.Contains(line, "ENVELOPE") || strings.Contains(line, "BODY") {
						t.Fatal(line)
					}
				}
				if strings.Contains(line, "UID SEARCH") {
					searches++
				}
			}
			if scans != 1 || changed != (searches == 1) {
				t.Fatal(scans, searches)
			}
			if _, ok := present[13]; ok != changed {
				t.Fatal("did not resolve change during fetch")
			}
			if len(flags) != 2 || !flags[10] || flags[12] {
				t.Fatal(flags)
			}
			old := []Email{{UID: 10}, {UID: 11, IsRead: true}}
			merged := mergeSync(old, present, flags, []Email{{UID: 12}})
			if len(merged) != 2 || merged[0].UID != 12 || merged[0].IsRead || merged[1].UID != 10 || !merged[1].IsRead {
				t.Fatal(merged)
			}
		})
	}
}
