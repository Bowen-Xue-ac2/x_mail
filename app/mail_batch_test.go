package app

import (
	tea "charm.land/bubbletea/v2"
	"errors"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
	"slices"
	"strings"
	"testing"
)

type batchService struct {
	daemonclient.Service
	from, to string
	moved    []uint32
	queued   []string
	failed   bool
}

func (s *batchService) FetchFolders(id string) ([]backend.Folder, error) {
	return []backend.Folder{{Name: "INBOX"}, {Name: "Bin", Attributes: []string{"\\Trash"}}}, nil
}
func (s *batchService) MoveEmails(id string, uids []uint32, src, dst string) error {
	s.moved, s.from, s.to = uids, src, dst
	return nil
}
func (s *batchService) QueueEmail(id string, to, cc, bcc []string, subject, body, html string, images, attachments map[string][]byte, reply string, refs []string, ss, es, sp, ep bool, delay int, raw []byte) (string, error) {
	if len(to) != 1 || len(cc)+len(bcc)+len(images)+len(attachments) != 0 || html != "" || len(refs) != 2 || refs[1] != reply || id != "a" {
		panic("unsafe envelope")
	}
	s.queued = append(s.queued, to[0]+" "+reply+" "+body)
	if s.failed {
		return "", errors.New("test: unconfirmed")
	}
	return "queued", nil
}
func setupMailBatch(t *testing.T, trash bool) (*Model, *batchService, tui.InboxBatchMsg) {
	t.Helper()
	m := newTestModel(t)
	svc := &batchService{}
	m.service = svc
	m.config = &config.Config{Accounts: []config.Account{{ID: "a", Email: "me@example.org", Protocol: "maildir"}}}
	m.folderInbox = tui.NewFolderInbox([]string{"INBOX", "Bin"}, m.config.Accounts)
	m.current = m.folderInbox
	req := tui.InboxBatchMsg{Trash: trash, FolderName: "INBOX", Emails: []fetcher.Email{
		{AccountID: "a", UID: 7, From: "One <x@example.org>", ReplyTo: []string{"x2@example.org"}, Body: "<p>hello</p>", BodyMIMEType: "text/html", Subject: "One", MessageID: "<1@x>", References: []string{"<0@x>"}},
		{AccountID: "a", UID: 6, From: "two@example.org", Subject: "Two", MessageID: "<2@x>", Body: "two ![bad](mail_batch_test.go)", References: []string{"<0@x>"}},
	}}
	m.store.SetFolder("INBOX", slices.Clone(req.Emails))
	m.folderInbox.SetEmails(req.Emails, m.config.Accounts)
	m.updateBatch(req)
	if m.batch == nil {
		t.Fatal("batch refused")
	}
	return m, svc, req
}
func batchKey(m *Model, key rune) tea.Cmd {
	_, cmd := m.updateBatch(tea.KeyPressMsg{Code: key, Text: string(key)})
	return cmd
}
func previewBatch(t *testing.T, m *Model) {
	t.Helper()
	m.batch.input.SetValue("shared text")
	_, read := m.updateBatch(tea.KeyPressMsg{Mod: tea.ModCtrl, Code: 's'})
	if read == nil {
		t.Fatal("no preview")
	}
	m.updateBatch(read())
	if m.batch.phase != batchReview || m.batch.draft.To != "x2@example.org" {
		t.Fatal("no reply-to preview")
	}
}
func TestMailBatchPreviewQueue(t *testing.T) {
	m, s, _ := setupMailBatch(t, false)
	previewBatch(t, m)
	if len(s.queued) != 0 || !strings.Contains(m.View().Content, "shared text") {
		t.Fatal("preview")
	}
	_, _ = m.updateBatch(tea.PasteMsg{Content: "y"})
	_, _ = m.updateBatch(tea.KeyPressMsg{Code: 'y', Text: "y", IsRepeat: true})
	if m.batch.phase != batchReview {
		t.Fatal("key repeat queued a reply")
	}
	job := batchKey(m, 'y')
	if job == nil || batchKey(m, 'y') != nil {
		t.Fatal("double submit")
	}
	done := job()
	_, read := m.updateBatch(done)
	m.updateBatch(done)
	if read == nil || len(s.queued) != 1 || !strings.Contains(s.queued[0], "x2@example.org <1@x> shared text") || !strings.Contains(s.queued[0], "> hello") {
		t.Fatal("first quote")
	}
	m.updateBatch(read())
	if m.batch.draft.To != "two@example.org" || len(s.queued) != 1 {
		t.Fatal("second preview")
	}
	m.updateBatch(batchKey(m, 'y')())
	if m.batch != nil || len(s.queued) != 2 || !strings.Contains(s.queued[1], "two@example.org <2@x>") || !strings.Contains(s.queued[1], "![bad]") || strings.Contains(s.queued[1], "hello") {
		t.Fatal("crossed threads")
	}
}
func TestMailBatchStop(t *testing.T) {
	m, s, _ := setupMailBatch(t, false)
	previewBatch(t, m)
	m.updateBatch(batchKey(m, 'n')())
	m.updateBatch(tea.KeyPressMsg{Code: tea.KeyEsc})
	if len(s.queued) != 0 || m.batch != nil {
		t.Fatal("skip, cancel")
	}
	m, s, _ = setupMailBatch(t, false)
	previewBatch(t, m)
	s.failed = true
	m.updateBatch(batchKey(m, 'y')())
	if len(s.queued) != 1 || m.batch != nil {
		t.Fatal("replayed")
	}
	m, s, _ = setupMailBatch(t, false)
	previewBatch(t, m)
	m.store.Emails = nil
	batchKey(m, 'y')
	if len(s.queued) != 0 || m.batch != nil {
		t.Fatal("stale submitted")
	}
}

// Exercise the actual keyboard route, including the Todoist host. Do not start
// the app, daemon or rail polling loops. Only the fake service receives writes.
func TestMailBatchInboxRoute(t *testing.T) {
	for _, trash := range []bool{false, true} {
		m, s, _ := setupMailBatch(t, trash)
		m.batch = nil
		t.Setenv("X_WORK_PLAIN", "0")
		host := WithTodo(m)
		host.Update(tea.WindowSizeMsg{Width: 144, Height: 32})
		space := tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
		host.Update(space)
		host.Update(tea.KeyPressMsg{Code: tea.KeyDown})
		host.Update(space)
		if !m.folderInbox.GetInbox().HasSelection() {
			t.Fatal("selection did not reach inbox")
		}
		k := tea.KeyPressMsg{Code: 'r', Mod: tea.ModShift, Text: "R"}
		if trash {
			k = tea.KeyPressMsg{Code: 'd', Text: "d"}
		}
		_, cmd := host.Update(k)
		for _, msg := range runBatch(cmd) {
			if req, ok := msg.(tui.InboxBatchMsg); ok {
				host.Update(req)
			}
		}
		if m.batch == nil || len(m.batch.request.Emails) != 2 || m.batch.request.Trash != trash {
			t.Fatal("batch not routed", trash, k.String())
		}
		if !trash {
			host.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
			host.Update(tea.KeyPressMsg{Code: 'd', Text: "d"})
			_, cmd = host.Update(tea.KeyPressMsg{Code: 's', Mod: tea.ModCtrl})
			for _, msg := range runBatch(cmd) {
				if b, ok := msg.(batchBody); ok {
					host.Update(b)
				}
			}
			if m.batch.phase != batchReview || m.batch.draft.Body != "cd" || !strings.Contains(host.View().Content, "Reply 1 of 2") {
				t.Fatal("reply keystrokes escaped to another pane")
			}
		}
		host.Update(tea.KeyPressMsg{Code: tea.KeyEsc})
		if len(s.queued) > 0 || len(s.moved) > 0 || m.batch != nil {
			t.Fatal("unexpected write")
		}
	}
}

func TestMailBatchTrashOnly(t *testing.T) {
	m, s, req := setupMailBatch(t, true)
	if len(s.moved) != 0 {
		t.Fatal("early move")
	}
	job := batchKey(m, 'y')
	if job == nil || batchKey(m, 'y') != nil {
		t.Fatal("move confirmation")
	}
	m.updateBatch(job())
	if s.from != "INBOX" || s.to != "Bin" || !slices.Equal(s.moved, []uint32{7, 6}) || m.batch != nil {
		t.Fatal("wrong move")
	}
	list, _ := s.FetchFolders("a")
	if _, err := batchTrashFolder(&m.config.Accounts[0], "Bin", list); err == nil {
		t.Fatal("trash expunge")
	}
	if _, err := batchTrashFolder(&m.config.Accounts[0], "INBOX", nil); err == nil {
		t.Fatal("unknown trash")
	}
	req.Emails[1].AccountID = "b"
	if validBatch(req) {
		t.Fatal("mixed")
	}
}
