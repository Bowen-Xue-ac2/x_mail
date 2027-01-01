package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net/mail"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Bowen-Xue-ac2/x_work/transfer"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/send"
	"github.com/floatpane/matcha/sender"
)

const fileUsage = `files [FOLDER] UID [--from ACCOUNT] [--json]
download [FOLDER] UID [N|1,3-5|all] [--out DIR] [--from ACCOUNT] [--json]
upload PATH... --to ADDRESS [--subject TITLE] [--body TEXT] [--from ACCOUNT] [--cc ADDRESS] [--bcc ADDRESS] [--apply]
  files INBOX 42    ·    download INBOX 42 all --out "D:\My files"
  upload "D:\My files\report.pdf" --to reader@example.org --subject "Review"
  Shell: upload --apply sends the last preview once. cancel discards it.
  Direct: repeat the full command with --apply to send one email.
  Use the UID printed by fetch. The shell remembers its account and folder.`

type fileRow struct {
	Number int    `json:"number"`
	Name   string `json:"name"`
	MIME   string `json:"mime,omitempty"`
	Inline bool   `json:"inline,omitempty"`
	Path   string `json:"path,omitempty"`
	Bytes  int64  `json:"bytes"`
}

var loadPart = fetcher.FetchAttachmentFromMailbox

func fileOptions(line string, defaults []string) []string {
	command, _, _ := strings.Cut(line, " ")
	switch command {
	case "upload":
		return []string{"--to", "--from", "--cc", "--bcc", "--subject", "--body", "--attach", "--apply", "--help"}
	case "download":
		return []string{"INBOX", "all", "--out", "--from", "--json", "--help"}
	case "files", "attachments":
		return []string{"INBOX", "--from", "--json", "--help"}
	}
	return defaults
}

func RunFiles(args []string) error    { return mailFiles(false, args, nil) }
func RunDownload(args []string) error { return mailFiles(true, args, nil) }

func mailFiles(download bool, args []string, session *taskOutput) error {
	fs := flag.NewFlagSet("files", flag.ContinueOnError)
	fs.SetOutput(ErrOut)
	from := fs.String("from", "", "mail account")
	jsonMode := fs.Bool("json", false, "output JSON")
	out := ""
	if download {
		fs.StringVar(&out, "out", "", "destination directory (default Downloads)")
	}
	fs.Usage = func() { fmt.Fprintln(Out, fileUsage) }
	p, e := parseInterspersed(fs, args)
	if errors.Is(e, flag.ErrHelp) {
		return nil
	}
	if e != nil {
		return e
	}
	if len(p) == 0 {
		return errors.New(fileUsage)
	}
	folder := ""
	if _, err := strconv.ParseUint(p[0], 10, 32); err != nil {
		folder = p[0]
		p = p[1:]
	}
	if len(p) == 0 || len(p) > 1 && !download {
		return errors.New(fileUsage)
	}
	uid, e := strconv.ParseUint(p[0], 10, 32)
	if e != nil || uid == 0 {
		return errors.New("use a positive message UID from fetch")
	}
	configFile, account, e := resolveAccount(*from)
	if e != nil {
		return e
	}
	if session != nil && session.account != "" && *from == "" {
		account = configFile.GetAccountByID(session.account)
		if account == nil {
			return errors.New("mail account changed, run fetch again")
		}
	}
	if folder == "" && session != nil && session.account == account.ID {
		folder = session.folder
	}
	folder = NormalizeFolder(folder)
	svc := NewServiceFunc(configFile, false)
	defer svc.Close()
	_, _, atts, e := svc.FetchEmailBody(account.ID, folder, uint32(uid))
	if e != nil {
		return fmt.Errorf("cannot load attachments: %w", e)
	}
	indices := make([]int, len(atts))
	for i := range indices {
		indices[i] = i
	}
	if download {
		spec := strings.Join(p[1:], "")
		indices, e = transfer.Select(spec, len(atts))
		if e != nil {
			return e
		}
	}
	rows := make([]fileRow, 0, len(indices))
	for _, i := range indices {
		a := atts[i]
		row := fileRow{Number: i + 1, Name: transfer.Name(a.Filename), MIME: transfer.Clean(a.MIMEType), Inline: a.Inline, Bytes: -1}
		if a.Data != nil {
			row.Bytes = int64(len(a.Data))
		}
		if download {
			row.Path, row.Bytes, e = savePart(account, folder, uint32(uid), a, out)
			if e != nil {
				if *jsonMode {
					if err := json.NewEncoder(Out).Encode(rows); err != nil {
						return err
					}
				}
				return fmt.Errorf("attachment %d (%s) failed after %d saved: %w", i+1, row.Name, len(rows), e)
			}
		}
		rows = append(rows, row)
		if !*jsonMode {
			label := row.MIME
			if a.Inline {
				label += " · inline"
			}
			if download {
				label = transfer.Clean(row.Path)
			}
			size := ""
			if row.Bytes >= 0 {
				size = fmt.Sprintf(" · %d B", row.Bytes)
			}
			fmt.Fprintf(Out, "  %02d  %s  %s%s\n", row.Number, row.Name, label, size)
		}
	}
	if *jsonMode {
		return json.NewEncoder(Out).Encode(rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(Out, "  No attachments")
	} else if !download {
		fmt.Fprintf(Out, "  download \"%s\" %d all  ·  --out DIR\n", transfer.Clean(folder), uid)
	}
	return nil
}

func savePart(account *config.Account, folder string, uid uint32, a backend.Attachment, dir string) (string, int64, error) {
	data := a.Data
	if data == nil {
		if a.PartID == "" {
			return "", 0, errors.New("missing MIME part ID")
		}
		var err error
		data, err = loadPart(account, folder, uid, a.PartID, a.Encoding)
		if err != nil {
			return "", 0, err
		}
	}
	return transfer.Save(dir, a.Filename, bytes.NewReader(data))
}

type outgoingFiles struct {
	to, cc, bcc []string
	title, body string
	files       []transfer.File
}

func addresses(raw string) ([]string, error) {
	if raw == "" {
		return nil, nil
	}
	if strings.ContainsAny(raw, "\r\n") {
		return nil, errors.New("invalid address")
	}
	list, e := mail.ParseAddressList(raw)
	if e != nil {
		return nil, errors.New("invalid recipient list")
	}
	var out []string
	for _, a := range list {
		out = append(out, a.Address)
	}
	return out, nil
}

var deliverFiles = func(a *config.Account, v outgoingFiles) (bool, error) {
	files := map[string][]byte{}
	for _, f := range v.files {
		files[f.Name] = f.Data
	}
	// Plain text keeps Markdown image references from adding unreviewed files.
	raw, err := sender.SendEmail(a, v.to, v.cc, v.bcc, v.title, v.body, "", nil, files, "", nil, a.SMIMESignByDefault, false, a.PGPSignByDefault, false)
	if err != nil {
		return false, errors.New("send not confirmed, check Sent before retrying")
	}
	if a.ServiceProvider != "gmail" {
		return true, fetcher.AppendToSentMailbox(a, raw)
	}
	return true, nil
}

type mailPreview struct {
	account, sender string
	message         outgoingFiles
}

func RunUpload(args []string) error { return uploadMail(args, nil) }

func uploadMail(args []string, session *taskOutput) error {
	if session != nil {
		preview := session.upload
		session.upload = nil
		if len(args) == 1 && args[0] == "--apply" {
			if preview == nil {
				return errors.New("no pending attachment preview")
			}
			return submitMail(preview)
		}
	}
	fs := flag.NewFlagSet("upload", flag.ContinueOnError)
	fs.SetOutput(ErrOut)
	from := fs.String("from", "", "mail account")
	to := fs.String("to", "", "recipients")
	cc := fs.String("cc", "", "cc")
	bcc := fs.String("bcc", "", "bcc")
	title := fs.String("subject", "", "subject")
	body := fs.String("body", "", "plain text")
	apply := fs.Bool("apply", false, "send once")
	var extra send.StringSliceFlag
	fs.Var(&extra, "attach", "file path")
	fs.Usage = func() { fmt.Fprintln(Out, fileUsage) }
	paths, e := parseInterspersed(fs, args)
	if errors.Is(e, flag.ErrHelp) {
		return nil
	}
	if e != nil {
		return e
	}
	v := outgoingFiles{title: *title, body: *body}
	if v.to, e = addresses(*to); e != nil || len(v.to) == 0 {
		return errors.New("upload requires --to ADDRESS")
	}
	if v.cc, e = addresses(*cc); e != nil {
		return e
	}
	if v.bcc, e = addresses(*bcc); e != nil {
		return e
	}
	if strings.ContainsAny(v.title+*from, "\r\n") {
		return errors.New("invalid header")
	}
	paths = append(paths, extra...)
	if len(paths) == 0 {
		return errors.New(fileUsage)
	}
	v.files, e = transfer.Read(paths, transfer.Limit)
	if e != nil {
		return e
	}
	if v.title == "" {
		v.title = filepath.Base(v.files[0].Name)
	}
	label := *from
	var preview *mailPreview
	if session != nil || *apply {
		cfg, account, err := resolveAccount(*from)
		if err != nil {
			return err
		}
		if session != nil && session.account != "" && *from == "" {
			account = cfg.GetAccountByID(session.account)
		}
		if account == nil || account.ID == "" {
			return errors.New("mail account changed, run fetch again")
		}
		label = account.GetSendAsEmail()
		preview = &mailPreview{account: account.ID, sender: label, message: v}
	}
	if label == "" {
		label = "default"
	}
	fmt.Fprintf(Out, "  %s → %s  ·  %s\n", transfer.Clean(label), strings.Join(v.to, ", "), transfer.Clean(v.title))
	if len(v.cc) > 0 {
		fmt.Fprintln(Out, "  Cc", strings.Join(v.cc, ", "))
	}
	if len(v.bcc) > 0 {
		fmt.Fprintln(Out, "  Bcc", strings.Join(v.bcc, ", "))
	}
	for i, f := range v.files {
		fmt.Fprintf(Out, "  %02d  %s  ·  %d B\n", i+1, f.Name, len(f.Data))
	}
	if !*apply {
		if session != nil {
			session.upload = preview
			fmt.Fprintln(Out, "  Preview only · upload --apply to send · cancel to discard")
			return nil
		}
		fmt.Fprintln(Out, "  Preview only · repeat with --apply to send")
		return nil
	}
	return submitMail(preview)
}

func submitMail(preview *mailPreview) error {
	cfg, err := configLoadConfig()
	if err != nil {
		return err
	}
	account := cfg.GetAccountByID(preview.account)
	if account == nil || account.GetSendAsEmail() != preview.sender {
		return errors.New("mail account changed, preview again")
	}
	sent, e := deliverFiles(account, preview.message)
	if !sent {
		if e != nil {
			return e
		}
		return errors.New("send unconfirmed")
	}
	if e != nil {
		fmt.Fprintln(Out, "  Sent · copy to Sent failed, do not resend")
	} else {
		fmt.Fprintln(Out, "  Sent")
	}
	return nil
}
