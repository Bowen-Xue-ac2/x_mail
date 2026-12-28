package app

import (
	"errors"
	"fmt"
	"net/mail"
	"slices"
	"strings"
	"unicode"

	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/htmltext"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/tui"
)

const (
	batchCompose    = "compose"
	batchRead       = "loading"
	batchReview     = "review"
	batchTrash      = "trash"
	batchSubmitting = "submitting"
)

type mailBatch struct {
	request                        tui.InboxBatchMsg
	account                        config.Account
	input                          textarea.Model
	phase                          string
	index, queued, skipped, offset int
	draft                          tui.SendEmailMsg
	notice                         string
}
type batchBody struct {
	batch *mailBatch
	index int
	draft tui.SendEmailMsg
	err   error
}
type batchResult struct {
	batch  *mailBatch
	index  int
	ok     bool
	detail string
}

func (b *mailBatch) resize(w, h int) {
	b.input.SetWidth(max(1, w-4))
	b.input.SetHeight(max(1, h-8))
}

func validBatch(msg tui.InboxBatchMsg) bool {
	if len(msg.Emails) == 0 || msg.FolderName == "" {
		return false
	}
	seen := map[uint32]bool{}
	for _, e := range msg.Emails {
		if e.UID == 0 || e.AccountID == "" || e.AccountID != msg.Emails[0].AccountID || seen[e.UID] {
			return false
		}
		seen[e.UID] = true
	}
	return true
}

func (m *Model) batchStillCurrent(b *mailBatch) bool {
	if m.folderInbox == nil || m.current != m.folderInbox || m.folderName() != b.request.FolderName || m.config == nil || m.store == nil {
		return false
	}
	account := m.config.GetAccountByID(b.account.ID)
	if account == nil || account.Email != b.account.Email || account.GetSendAsEmail() != b.account.GetSendAsEmail() {
		return false
	}
	check := b.request.Emails
	if !b.request.Trash {
		check = check[b.index : b.index+1]
	}
	for _, old := range check {
		e := m.store.GetEmailByUIDAndAccount(old.UID, old.AccountID)
		if e == nil || e.MessageID != old.MessageID || e.From != old.From || e.Subject != old.Subject || !e.Date.Equal(old.Date) || !slices.Equal(e.ReplyTo, old.ReplyTo) {
			return false
		}
	}
	return true
}

func (m *Model) openBatch(msg tui.InboxBatchMsg) tea.Cmd {
	if m.batch != nil || !validBatch(msg) || m.config == nil {
		return m.showErrorCmd("Select mail in a single folder and account")
	}
	a := m.config.GetAccountByID(msg.Emails[0].AccountID)
	if a == nil {
		return m.showErrorCmd("Mailbox unavailable")
	}
	b := &mailBatch{request: msg, account: *a, phase: batchCompose}
	if !m.batchStillCurrent(b) {
		return m.showErrorCmd("Selection changed · refresh and select again")
	}
	m.batch = b
	if msg.Trash {
		b.phase = batchTrash
		return nil
	}
	b.input = textarea.New()
	b.input.Prompt = ""
	b.input.ShowLineNumbers = false
	b.input.CharLimit = 0
	b.input.MaxHeight = 0
	b.input.Placeholder = "Write the shared reply here…"
	b.resize(m.width, m.height)
	return b.input.Focus()
}

// Remove terminal control and bidirectional override characters. A recipient,
// quote or header must not be able to redraw the confirmation controls.
func visibleMail(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == '\n':
			return r
		case r == '\t':
			return ' '
		case unicode.IsControl(r) || unicode.In(r, unicode.Bidi_Control):
			return -1
		}
		return r
	}, ansi.Strip(strings.ReplaceAll(s, "\r\n", "\n")))
}
func mailLine(s string) string { return strings.Join(strings.Fields(visibleMail(s)), " ") }

func makeBatchReply(e fetcher.Email, a config.Account, text, signature string) (tui.SendEmailMsg, error) {
	var empty tui.SendEmailMsg
	if a.ID != e.AccountID || a.ID == "" || strings.TrimSpace(text) == "" {
		return empty, errors.New("empty reply or account mismatch")
	}
	addresses := e.ReplyTo
	if len(addresses) == 0 {
		addresses = []string{e.From}
	}
	var recipients []string
	for _, address := range addresses {
		if strings.ContainsAny(address, "\r\n") {
			return empty, errors.New("invalid reply address")
		}
		parsed, err := mail.ParseAddress(address)
		if err != nil || parsed.Address == "" || strings.ContainsAny(parsed.Address, ",;\r\n") || visibleMail(parsed.Address) != parsed.Address {
			return empty, errors.New("invalid reply address")
		}
		if !slices.Contains(recipients, parsed.Address) {
			recipients = append(recipients, parsed.Address)
		}
	}
	subject := mailLine(e.Subject)
	if !strings.HasPrefix(strings.ToLower(subject), "re:") {
		subject = "Re: " + subject
	}
	body := e.Body
	if strings.Contains(strings.ToLower(e.BodyMIMEType), "html") {
		body = htmltext.HTMLToText(body)
	}
	body = strings.TrimSpace(visibleMail(body))
	if body == "" {
		body = "[No text content]"
	}
	quote := fmt.Sprintf("\n\nOn %s, %s wrote:\n> %s", e.Date.Local().Format("Jan 2, 2006 at 3:04 PM"), mailLine(e.From), strings.ReplaceAll(body, "\n", "\n> "))
	references := slices.Clone(e.References)
	if e.MessageID != "" {
		references = append(references, e.MessageID)
	}
	for _, id := range references {
		if strings.ContainsAny(id, "\r\n") {
			return empty, errors.New("invalid threading headers")
		}
	}
	return tui.SendEmailMsg{To: strings.Join(recipients, ", "), Subject: subject, AccountID: a.ID, Body: visibleMail(text), Signature: visibleMail(signature), QuotedText: quote, PlainTextOnly: true, InReplyTo: e.MessageID, References: references, SignSMIME: a.SMIMESignByDefault, SignPGP: a.PGPSignByDefault}, nil
}

func (m *Model) nextBatchReply(b *mailBatch) tea.Cmd {
	if b.index >= len(b.request.Emails) {
		return m.closeBatch(b, "")
	}
	if !m.batchStillCurrent(b) {
		return m.closeBatch(b, "Selection changed · stopped")
	}
	b.phase, b.offset, b.notice = batchRead, 0, ""
	b.draft = tui.SendEmailMsg{}
	index, acc, folder, text := b.index, b.account, b.request.FolderName, b.input.Value()
	e := b.request.Emails[index]
	return func() tea.Msg {
		if strings.TrimSpace(e.Body) == "" {
			var err error
			e.Body, e.BodyMIMEType, _, err = fetcher.FetchFolderEmailBody(&acc, folder, e.UID)
			if err != nil {
				return batchBody{batch: b, index: index, err: errors.New(fetcher.ReadErrorKind(err))}
			}
		}
		signature, _ := config.LoadSignatureForAccount(&acc)
		draft, err := makeBatchReply(e, acc, text, signature)
		return batchBody{batch: b, index: index, draft: draft, err: err}
	}
}

func (m *Model) closeBatch(b *mailBatch, reason string) tea.Cmd {
	m.batch = nil
	if m.folderInbox != nil && (b.queued > 0 || b.index == len(b.request.Emails)) {
		m.folderInbox.GetInbox().ClearSelection()
	}
	if !b.request.Trash {
		if reason != "" {
			reason += " · "
		}
		reason += fmt.Sprintf("%d queued · %d skipped · %d untouched", b.queued, b.skipped, len(b.request.Emails)-b.index)
	}
	if reason == "" {
		return nil
	}
	return m.showInfoCmd(reason)
}

// An unverified or already selected Trash folder is never a move target.
func batchTrashFolder(a *config.Account, src string, folders []backend.Folder) (string, error) {
	var preferred, fallback string
	for _, f := range folders {
		if strings.EqualFold(f.Name, fetcher.GetTrashMailbox(a)) {
			fallback = f.Name
		}
		for _, attr := range f.Attributes {
			if strings.EqualFold(attr, "\\Trash") {
				if preferred != "" && preferred != f.Name {
					return "", errors.New("ambiguous Trash folder")
				}
				preferred = f.Name
			}
		}
	}
	if preferred == "" {
		preferred = fallback
	}
	if preferred == "" || src == "" || strings.EqualFold(src, preferred) || strings.EqualFold(src, fallback) {
		return "", errors.New("no separate Trash folder · nothing moved")
	}
	return preferred, nil
}

func (m *Model) submitBatch(b *mailBatch) tea.Cmd {
	if !m.batchStillCurrent(b) {
		return m.closeBatch(b, "Selection changed · stopped")
	}
	if !m.serviceReady() {
		b.notice = "Service not ready · wait, then confirm again"
		return m.ensureService()
	}
	svc, acc, index := m.service, b.account, b.index
	if b.phase == batchTrash {
		b.phase = batchSubmitting
		src := b.request.FolderName
		selection := b.request.Emails
		return func() tea.Msg {
			folders, err := svc.FetchFolders(acc.ID)
			if err != nil {
				return batchResult{b, index, false, "Trash lookup · " + fetcher.ReadErrorKind(err)}
			}
			dest, err := batchTrashFolder(&acc, src, folders)
			if err != nil {
				return batchResult{b, index, false, err.Error()}
			}
			if err = fetcher.MoveSelection(&acc, src, dest, selection, svc.MoveEmails); err != nil {
				switch err {
				case fetcher.ErrSelectionChanged, fetcher.ErrNoSafeMove, fetcher.ErrCopyUnconfirmed, fetcher.ErrMoveIncomplete:
					return batchResult{b, index, false, err.Error()}
				}
				return batchResult{b, index, false, "Move unconfirmed · refresh before retrying"}
			}
			return batchResult{b, index, true, fmt.Sprintf("%d moved to Trash", len(selection))}
		}
	}
	if b.phase != batchReview || b.draft.To == "" || b.draft.AccountID != acc.ID {
		return nil
	}
	b.phase = batchSubmitting
	deps := m.sendEmailDependencies()
	snapshot := *m.config
	snapshot.Accounts = []config.Account{acc}
	deps.Config = &snapshot
	job := send.SendEmailCmd(deps, b.draft)
	return func() tea.Msg {
		_, ok := job().(tui.EmailQueuedMsg)
		return batchResult{batch: b, index: index, ok: ok}
	}
}

func (m *Model) updateBatch(msg tea.Msg) (bool, tea.Cmd) {
	b := m.batch
	switch v := msg.(type) {
	case tui.InboxBatchMsg:
		if b != nil {
			return true, nil
		}
		return true, m.openBatch(v)
	case batchBody:
		if b == nil || b != v.batch || b.phase != batchRead || b.index != v.index {
			return true, nil
		}
		b.phase = batchReview
		if v.err != nil {
			b.notice = "Read failed · " + v.err.Error()
		} else {
			b.draft = v.draft
		}
		return true, nil
	case batchResult:
		if b == nil || b != v.batch || b.phase != batchSubmitting || b.index != v.index {
			return true, nil
		}
		if b.request.Trash {
			if m.folderInbox != nil {
				m.folderInbox.GetInbox().ClearSelection()
				m.folderInbox.CloseSplitPreview()
			}
			notice := m.closeBatch(b, v.detail)
			if m.folderInbox != nil && m.folderName() == b.request.FolderName {
				return true, tea.Batch(notice, m.queueFolderRead(b.request.FolderName, true))
			}
			return true, notice
		}
		if !v.ok {
			return true, m.closeBatch(b, "Queue unconfirmed · stopped, check Outbox before retrying")
		}
		b.queued++
		b.index++
		return true, m.nextBatchReply(b)
	}
	if b == nil {
		return false, nil
	}
	switch k := msg.(type) {
	case tea.WindowSizeMsg:
		if !b.request.Trash {
			b.resize(k.Width, k.Height)
		}
		return false, nil
	case tea.KeyPressMsg:
		key := k.String()
		if b.phase == batchSubmitting {
			return true, nil
		}
		if key == "esc" || key == "ctrl+c" {
			return true, m.closeBatch(b, "Cancelled")
		}
		if b.phase == batchCompose {
			if key == "ctrl+s" {
				if strings.TrimSpace(visibleMail(b.input.Value())) == "" {
					b.notice = "Type a reply first"
					return true, nil
				}
				b.input.Blur()
				return true, m.nextBatchReply(b)
			}
			var c tea.Cmd
			b.input, c = b.input.Update(k)
			return true, c
		}
		if b.phase == batchRead {
			return true, nil
		}
		if k.IsRepeat && (key == "y" || key == "n") {
			return true, nil
		}
		switch key {
		case "up", "k":
			b.offset = max(0, b.offset-1)
		case "down", "j":
			b.offset++
		case "pgdown":
			b.offset += max(1, m.height-8)
		case "pgup":
			b.offset = max(0, b.offset-max(1, m.height-8))
		case "home":
			b.offset = 0
		case "y":
			return true, m.submitBatch(b)
		case "n":
			if b.request.Trash {
				return true, m.closeBatch(b, "Cancelled")
			}
			b.index++
			b.skipped++
			return true, m.nextBatchReply(b)
		}
		return true, nil
	case tea.PasteMsg:
		if b.phase == batchCompose {
			var c tea.Cmd
			b.input, c = b.input.Update(k)
			return true, c
		}
		return true, nil
	case tea.MouseMsg, tea.KeyReleaseMsg, tui.HintPressMsg:
		return true, nil
	}
	return false, nil
}

func (b *mailBatch) view(width, height int) tea.View {
	w := max(1, width-3)
	heading := fmt.Sprintf("X_mail  /  Reply %d of %d  ·  %d queued  ·  %d skipped", b.index+1, len(b.request.Emails), b.queued, b.skipped)
	hint := "↑↓ scroll   y queue this reply   n skip   Esc stop"
	var content string
	switch b.phase {
	case batchTrash:
		heading = fmt.Sprintf("X_mail  /  Move %d messages from %s to Trash?", len(b.request.Emails), mailLine(b.request.FolderName))
		hint = "↑↓ scroll   y move to Trash   Esc cancel"
		var lines []string
		for i, e := range b.request.Emails {
			lines = append(lines, fmt.Sprintf("%02d  %s  ·  %s", i+1, mailLine(e.From), mailLine(e.Subject)))
		}
		content = strings.Join(lines, "\n")
	case batchCompose:
		heading = fmt.Sprintf("X_mail  /  %d individual replies  ·  %s", len(b.request.Emails), mailLine(b.account.GetSendAsEmail()))
		hint = "Enter newline   Ctrl+S preview   Esc cancel"
		content = b.input.View()
	case batchSubmitting:
		if b.request.Trash {
			heading = fmt.Sprintf("X_mail  /  Moving %d messages to Trash", len(b.request.Emails))
		}
		hint = "Submitting once…"
	case batchRead:
		hint = "Loading original…   Esc cancel"
	case batchReview:
		if b.draft.To == "" {
			hint = "n skip   Esc stop"
		} else {
			d := b.draft
			content = "From  " + mailLine(b.account.GetSendAsEmail()) + "\nTo    " + d.To + "\n" + d.Subject + "\n\n" + send.BuildSendBody(d.Body, d.Signature, d.QuotedText)
		}
	}
	if b.phase != batchCompose {
		lines := strings.Split(ansi.Hardwrap(content, w, true), "\n")
		rows := max(1, height-6)
		b.offset = min(max(b.offset, 0), max(0, len(lines)-rows))
		content = strings.Join(lines[b.offset:min(b.offset+rows, len(lines))], "\n")
	}
	v := tea.NewView(ansi.Truncate(heading, w, "…") + "\n" + ansi.Truncate(hint, w, "…") + "\n" + ansi.Truncate(b.notice, w, "…") + "\n\n" + content)
	v.AltScreen = true
	return v
}
