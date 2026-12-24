package cli

import (
	"context"
	"errors"
	"github.com/floatpane/matcha/backend"
	"testing"
	"time"
)

type sampleMailbox struct {
	t     *testing.T
	since time.Time
	fail  bool
}

func (s sampleMailbox) FetchFolders(string) ([]backend.Folder, error) {
	return []backend.Folder{{Name: "Other"}, {Name: "Everything", Attributes: []string{"\\All"}}, {Name: "INBOX"}, {Name: "Drafts"}, {Name: "Sent Items", Attributes: []string{"\\Sent"}}, {Name: "Trash", Attributes: []string{"\\Trash"}}}, nil
}
func (s sampleMailbox) Search(id, name string, q backend.SearchQuery) ([]backend.Email, error) {
	if q.Since.After(s.since) || q.Limit <= 100 || q.Body != "" || id != "account" {
		s.t.Fatal("metadata scope")
	}
	item := backend.Email{UID: 7, Date: s.since.Add(20 * time.Second), From: "A <a@example.test>", Subject: "Plan", MessageID: "one"}
	switch name {
	case "INBOX":
		return []backend.Email{item, {UID: 8, Date: s.since.Add(-time.Hour)}, {AccountID: "elsewhere", UID: 33, Date: s.since}}, nil
	case "Everything":
		return []backend.Email{item, {UID: 1, Date: s.since, MessageID: "archived", IsRead: true}}, nil
	case "Sent Items":
		return []backend.Email{{UID: 3, Date: s.since, To: []string{"b@example.test"}, MessageID: "sent"}}, nil
	case "Trash":
		if s.fail {
			return nil, errors.New("offline")
		}
		return nil, nil
	default:
		s.t.Fatal(name)
	}
	return nil, nil
}
func TestMailTodoFeed(t *testing.T) {
	for _, fail := range []bool{true, false} {
		since := time.Now().Add(-24 * time.Hour)
		found, full := mailWindow(context.Background(), sampleMailbox{t, since, fail}, "account", "me@example.test", since)
		if full == fail || len(found) != 3 || !found[0].Unread || found[0].Source.Peer != "INBOX" || found[0].Source.Item != "7" || !found[1].Outgoing || found[1].From != "b@example.test" || found[2].Unread {
			t.Fatalf("wrong window %+v", found)
		}
	}
}
