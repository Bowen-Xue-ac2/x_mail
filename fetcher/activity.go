package fetcher

import (
	"context"
	"errors"
	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
)

// EnvelopeSession reuses one authenticated IMAP connection for the entire
// rolling window. EXAMINE and UID FETCH never fetch bodies or set Seen.
type EnvelopeSession struct {
	account *config.Account
	c       *imapclient.Client
	cancel  func() bool
}

func OpenEnvelopeSession(ctx context.Context, a *config.Account) (*EnvelopeSession, error) {
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if hasBackendProvider(a) {
		return nil, errors.New("expected IMAP")
	}
	c, e := connect(a)
	if e != nil {
		return nil, e
	}
	return &EnvelopeSession{account: a, c: c, cancel: context.AfterFunc(ctx, func() { _ = c.Close() })}, nil
}
func (s *EnvelopeSession) Close() { s.cancel(); _ = s.c.Close() }
func (s *EnvelopeSession) FetchFolders(id string) ([]backend.Folder, error) {
	if id != s.account.ID {
		return nil, errors.New("mismatched account")
	}
	list := s.c.List("", "*", &imap.ListOptions{ReturnSpecialUse: s.c.Caps().Has(imap.CapSpecialUse)})
	var out []backend.Folder
	for v := list.Next(); v != nil; v = list.Next() {
		f := backend.Folder{Name: v.Mailbox}
		for _, a := range v.Attrs {
			f.Attributes = append(f.Attributes, string(a))
		}
		out = append(out, f)
	}
	return out, list.Close()
}
func (s *EnvelopeSession) Search(id, folder string, q backend.SearchQuery) ([]backend.Email, error) {
	if id != s.account.ID {
		return nil, errors.New("mismatched account")
	}
	rows, e := searchSession(&s.c, s.account, folder, q, true)
	if e != nil {
		return nil, e
	}
	out := make([]backend.Email, 0, len(rows))
	for _, v := range rows {
		out = append(out, backend.Email{UID: v.UID, From: v.From, To: v.To, Subject: v.Subject, Date: v.Date, IsRead: v.IsRead, MessageID: v.MessageID, AccountID: id})
	}
	return out, nil
}
