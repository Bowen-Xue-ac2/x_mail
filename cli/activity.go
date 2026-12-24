package cli

import (
	"context"
	"net/mail"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
)

// The home pane never opens a message body, starts a daemon, or changes flags.
type envelopeReader interface {
	FetchFolders(string) ([]backend.Folder, error)
	Search(string, string, backend.SearchQuery) ([]backend.Email, error)
}

func RunWorkFeed(args []string) int {
	return desk.WorkFeed(context.Background(), args, func(_ bool) desk.ActivitySource {
		source := desk.ActivitySource{Name: "Mail"}
		if config.IsSecureModeEnabled() {
			return source
		}
		cfg, e := configLoadConfig()
		if e != nil || cfg == nil || len(cfg.Accounts) == 0 {
			return source
		}
		var ids []string
		for _, a := range cfg.Accounts {
			ids = append(ids, a.ID+"\x00"+a.Email)
		}
		slices.Sort(ids)
		source.Scope = strings.Join(ids, "\x01")
		source.Collect = func(ctx context.Context, since time.Time) desk.Feed {
			// The daemon RPC serializes only Raw and drops the structured date/limit.
			local := *cfg
			local.DisableDaemon = true
			f := desk.Feed{State: desk.FeedLive}
			for _, a := range local.Accounts {
				var messages []desk.Activity
				var complete bool
				switch a.Protocol {
				case "jmap", "maildir", "pop3":
					svc := NewServiceFunc(&local, false)
					messages, complete = mailWindow(ctx, svc, a.ID, a.Email, since)
					_ = svc.Close()
				default:
					session, err := fetcher.OpenEnvelopeSession(ctx, &a)
					if err == nil {
						messages, complete = mailWindow(ctx, session, a.ID, a.Email, since)
						session.Close()
					}
				}
				f.Items = append(f.Items, messages...)
				if !complete {
					f.State = desk.FeedPartial
				}
			}
			if f.State == desk.FeedPartial && len(f.Items) == 0 {
				f.State = desk.FeedMissing
			}
			return f
		}
		return source
	})
}

func hasAttr(f backend.Folder, k string) bool {
	for _, a := range f.Attributes {
		if strings.EqualFold(strings.TrimPrefix(a, "\\"), k) {
			return true
		}
	}
	return false
}
func mailFolders(folders []backend.Folder) []backend.Folder {
	var primary, sent, all, other, extra []backend.Folder
	seen := map[string]bool{}
	for _, f := range folders {
		if f.Name == "" || hasAttr(f, "Noselect") || hasAttr(f, "Drafts") || strings.EqualFold(f.Name, "Drafts") || strings.EqualFold(f.Name, "Outbox") || seen[f.Name] {
			continue
		}
		seen[f.Name] = true
		switch {
		case strings.EqualFold(f.Name, "INBOX"):
			primary = append(primary, f)
		case hasAttr(f, "Sent") || strings.EqualFold(f.Name, "Sent") || strings.EqualFold(f.Name, "Sent Items"):
			sent = append(sent, f)
		case hasAttr(f, "All"):
			all = append(all, f)
		case hasAttr(f, "Junk") || hasAttr(f, "Trash") || hasAttr(f, "Spam"):
			extra = append(extra, f)
		default:
			other = append(other, f)
		}
	}
	if len(primary) == 0 {
		primary = append(primary, backend.Folder{Name: "INBOX"})
	}
	// Gmail labels duplicate the same message. Prefer the inbox/sent UID so
	// tagging the same envelope from the mail reader uses the same origin.
	if len(all) > 0 {
		other = all
	}
	return slices.Concat(primary, sent, other, extra)
}

func mailWindow(ctx context.Context, svc envelopeReader, id, addr string, since time.Time) ([]desk.Activity, bool) {
	folders, e := svc.FetchFolders(id)
	complete := e == nil && len(folders) > 0
	var entries []desk.Activity
	seen := map[string]bool{}
	// IMAP SINCE has day precision and server-local dates. Include one earlier
	// day and apply the exact rolling timestamp to the returned envelopes.
	q := backend.SearchQuery{Since: since.Add(-24 * time.Hour), Limit: 50000}
	for _, folder := range mailFolders(folders) {
		if ctx.Err() != nil {
			return entries, false
		}
		messages, err := svc.Search(id, folder.Name, q)
		if err != nil {
			complete = false
			continue
		}
		if len(messages) >= int(q.Limit) {
			complete = false
		}
		sent := hasAttr(folder, "Sent") || strings.EqualFold(folder.Name, "Sent") || strings.EqualFold(folder.Name, "Sent Items")
		for _, v := range messages {
			if v.AccountID != "" && v.AccountID != id || v.UID == 0 || v.Date.Before(since) {
				continue
			}
			key := strings.TrimSpace(v.MessageID)
			if key != "" && seen[key] {
				continue
			}
			seen[key] = true
			from := v.From
			if parsed, e := mail.ParseAddress(v.From); e == nil {
				from = parsed.Address
			}
			out := sent || addr != "" && strings.EqualFold(from, addr)
			person := v.From
			if out && len(v.To) > 0 {
				person = strings.Join(v.To, ", ")
			}
			subject := v.Subject
			if subject == "" {
				subject = "(No subject)"
			}
			entries = append(entries, desk.Activity{When: v.Date.Unix(), Room: folder.Name, From: person, Body: subject, Outgoing: out, Unread: !out && !v.IsRead, Source: todo.Origin{App: "mail", Space: id, Peer: folder.Name, Item: strconv.FormatUint(uint64(v.UID), 10)}})
		}
	}
	return entries, complete
}
