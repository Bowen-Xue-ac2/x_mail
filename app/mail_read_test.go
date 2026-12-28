package app

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
	"io"
	"strings"
	"testing"
)

func TestMailReadRapidPreview(t *testing.T) {
	m := newTestModel(t)
	m.config = &config.Config{}
	fi := tui.NewFolderInbox([]string{"INBOX", "Archive"}, nil)
	m.folderInbox = fi
	m.current = fi
	choose := func(uid uint32, account, folder string) tea.Cmd {
		fi.OpenSplitPreview(uid, account, &fetcher.Email{UID: uid, AccountID: account})
		_, cmd := m.update(tui.UpdatePreviewMsg{UID: uid, AccountID: account, Folder: folder})
		return cmd
	}
	if choose(1, "preview-a", "Archive") != nil {
		t.Fatal("stale folder started a read")
	}
	first := choose(1, "preview-a", "INBOX")
	if first == nil || choose(1, "preview-a", "INBOX") != nil {
		t.Fatalf("duplicate uncached read · folder %q first missing %t active %d", m.folderName(), first == nil, len(m.previewReads))
	}
	for i := 2; i <= 80; i++ {
		if choose(uint32(i), "preview-a", "INBOX") != nil {
			t.Fatal("parallel read")
		}
	}
	if choose(1, "preview-b", "INBOX") == nil || choose(80, "preview-a", "INBOX") != nil {
		t.Fatal("account scope")
	}
	// No accounts are configured. fetchcmd will return account-not-found
	// without any network I/O. A stale error must not reach the reader.
	finished := first()
	_, last := m.update(finished)
	if last == nil || m.previewReads["preview-a"].request.UID != 80 || len(m.previewReads) != 2 {
		t.Fatal("latest read missing")
	}
	if _, cmd := m.update(finished); cmd != nil {
		t.Fatal("duplicate completion")
	}
	if choose(81, "preview-a", "INBOX") != nil || choose(80, "preview-a", "INBOX") != nil || m.previewReads["preview-a"].next.UID != 0 {
		t.Fatal("wrong pending target")
	}
	cached := &config.CachedEmailBody{UID: 999, AccountID: "preview-a", Body: "cached fixture", SizeBytes: 14}
	config.GetLRUInstance(m.config.GetBodyCacheThreshold()).Put("INBOX", cached.UID, cached.AccountID, cached)
	now := choose(cached.UID, cached.AccountID, "INBOX")
	if now == nil {
		t.Fatal("cache waited for a connection")
	}
	if payload, ok := now().(tui.PreviewBodyFetchedMsg); !ok || payload.Body != cached.Body {
		t.Fatal("cache miss")
	}
	fi.CloseSplitPreview()
	if _, cmd := m.update(last()); cmd != nil || m.previewReads["preview-a"] != nil {
		t.Fatal("closed preview reopened")
	}
}

func TestMailReadFullScreenTicket(t *testing.T) {
	m := newTestModel(t)
	failed := func() tea.Msg { return tui.EmailBodyFetchedMsg{UID: 7, AccountID: "a", Folder: "INBOX", Err: io.EOF} }
	prev := m.readerCmd(failed)
	next := m.readerCmd(failed)
	if _, cmd := m.update(prev()); cmd != nil || m.opening == nil {
		t.Fatal("old full reader replaced current")
	}
	m.current = tui.NewStatus("another view")
	if _, cmd := m.update(next()); cmd != nil || m.opening != nil {
		t.Fatal("reader returned after leaving")
	}
}

func TestMailReadRefreshOverlap(t *testing.T) {
	m := newTestModel(t)
	m.config = &config.Config{}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Archive"}, nil)
	m.current = m.folderInbox
	if m.queueFolderRead("INBOX", false) == nil || m.queueFolderRead("INBOX", false) != nil || m.folderReads["INBOX"] {
		t.Fatal("duplicate")
	}
	if m.queueFolderRead("INBOX", true) != nil || !m.folderReads["INBOX"] || m.queueFolderRead("Archive", false) == nil {
		t.Fatal("lost pending notification or other folder")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if dirty, ok := m.folderReads["INBOX"]; !ok || dirty {
		t.Fatal("missing trailing fetch")
	}
	m.Update(tui.FolderEmailsFetchedMsg{FolderName: "INBOX"})
	if _, ok := m.folderReads["INBOX"]; ok {
		t.Fatal("refresh stuck")
	}
}
func TestMailReadStalePreview(t *testing.T) {
	m := newTestModel(t)
	m.config = &config.Config{}
	fi := tui.NewFolderInbox([]string{"INBOX", "Archive"}, nil)
	m.folderInbox = fi
	m.current = fi
	fi.OpenSplitPreview(1, "a", &fetcher.Email{UID: 1, AccountID: "a"})
	for _, msg := range []tui.PreviewBodyFetchedMsg{{UID: 1, AccountID: "b", Folder: "INBOX", Err: io.EOF}, {UID: 2, AccountID: "a", Folder: "INBOX", Err: io.EOF}, {UID: 1, AccountID: "a", Folder: "Archive", Err: io.EOF}} {
		if _, cmd := m.update(msg); cmd != nil {
			t.Fatal("stale error reached preview")
		}
	}
	if s, k := displayMessageBody(" ", "text/html", 2); !strings.Contains(s, "2 attachment") || k != "text/plain" {
		t.Fatal(s)
	}
}
