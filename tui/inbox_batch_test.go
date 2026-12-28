package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"testing"
	"time"
)

func TestInboxBatchIndividualAndRange(t *testing.T) {
	emails := []fetcher.Email{
		{UID: 5, Subject: "first", AccountID: "a", Date: time.Unix(5, 0)},
		{UID: 4, Subject: "second", AccountID: "a", Date: time.Unix(4, 0)},
		{UID: 3, Subject: "third", AccountID: "a", Date: time.Unix(3, 0)},
	}
	a := []config.Account{{ID: "a", Email: "a@example.org"}}
	f := newLayoutFolderInbox(t, []string{"INBOX", "Other"}, a, emails, 120, 24)
	m := f.GetInbox()
	space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	f.Update(space)
	f.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	f.Update(tea.KeyPressMsg{Code: tea.KeyDown})
	f.Update(space)
	if !m.HasSelection() || len(m.selectedUIDs) != 2 || m.selectedUIDs[5] != "a" || m.selectedUIDs[3] != "a" {
		t.Fatal(m.selectedUIDs)
	}
	if m.isPicked(item{uid: 5, accountID: "b"}) {
		t.Fatal("UID collision")
	}
	f.SetEmails(append([]fetcher.Email{{UID: 6, Subject: "added", AccountID: "a", Date: time.Unix(6, 0)}}, emails...), a)
	for _, key := range []rune{'d', 'R'} {
		_, cmd := f.Update(tea.KeyPressMsg{Code: key, Text: string(key)})
		if cmd == nil {
			t.Fatal("command missing", key)
		}
		msg, ok := cmd().(InboxBatchMsg)
		if !ok || msg.FolderName != "INBOX" || msg.Trash != (key == 'd') || len(msg.Emails) != 2 || msg.Emails[0].UID != 5 || msg.Emails[1].UID != 3 {
			t.Fatalf("result %v: %+v", key, msg)
		}
	}
	f.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
	if m.HasSelection() {
		t.Fatal("esc")
	}
	m.list.Select(0)
	m.toggleVisualMode()
	m.list.Select(2)
	m.updateVisualSelection()
	if len(m.selectedUIDs) != 3 {
		t.Fatal(m.selectedUIDs)
	}
	m.SetFolderName("Other")
	if m.HasSelection() {
		t.Fatal("selection crossed folders")
	}
}

func TestInboxBatchAccountBoundary(t *testing.T) {
	a := []config.Account{{ID: "a", Email: "a@example.org"}, {ID: "b", Email: "b@example.org"}}
	m := NewInbox([]fetcher.Email{{UID: 5, Subject: "other", AccountID: "b", Date: time.Unix(3, 0)}, {UID: 5, Subject: "chosen", AccountID: "a", Date: time.Unix(2, 0)}}, a)
	m.SetSize(100, 30)
	m.list.Select(1)
	m.toggleVisualMode()
	m.list.Select(0)
	m.updateVisualSelection()
	if m.selectedUIDs[5] != "a" || m.togglePickedEmail() == nil {
		t.Fatal("reversed range switched mailbox")
	}
	m.SetEmails(nil, a)
	if _, ok := m.reviewSelection(true)().(NotifyMsg); !ok {
		t.Fatal("stale selected UID was actionable")
	}
}
