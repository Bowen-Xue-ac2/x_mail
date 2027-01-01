package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/floatpane/matcha/backend"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/daemonclient"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFilesWorkflow(t *testing.T) {
	oldCfg, oldSvc, oldOut, oldLoad, oldSend := configLoadConfig, NewServiceFunc, Out, loadPart, deliverFiles
	defer func() {
		configLoadConfig, NewServiceFunc, Out, loadPart, deliverFiles = oldCfg, oldSvc, oldOut, oldLoad, oldSend
	}()
	configLoadConfig = func() (*config.Config, error) {
		return &config.Config{Accounts: []config.Account{{ID: "a", Email: "first@example.org"}, {ID: "b", Email: "second@example.org"}}}, nil
	}
	svc := &mockReadService{AttachmentsToReturn: []backend.Attachment{
		{Filename: `..\样例 file.txt`, Data: []byte("one"), Inline: true},
		{Filename: "样例 file.txt", PartID: "2.1", Encoding: "base64"},
	}}
	NewServiceFunc = func(_ *config.Config, _ bool) daemonclient.Service { return svc }
	var out bytes.Buffer
	Out = &out
	calls := 0
	loadPart = func(a *config.Account, folder string, u uint32, part, enc string) ([]byte, error) {
		calls++
		if a.ID != "b" || u != 42 || folder != "All Mail" || part != "2.1" || enc != "base64" {
			t.Fatal("wrong MIME target")
		}
		return []byte("two"), nil
	}
	d := t.TempDir()
	session := &taskOutput{account: "b", folder: "All Mail"}
	if err := mailFiles(false, []string{"42", "--json"}, session); err != nil || calls != 0 || svc.LastFolder != "All Mail" || svc.LastAccountID != "b" || strings.Contains(out.String(), "one") {
		t.Fatal(out.String(), err)
	}
	out.Reset()
	if err := mailFiles(true, []string{"42", "1-3", "--out", d}, session); err == nil || calls != 0 {
		t.Fatal("accepted bad selection")
	}
	if err := RunDownload([]string{"All Mail", "42", "all", "--from", "second@example.org", "--json", "--out", d}); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	var rows []fileRow
	if json.Unmarshal(out.Bytes(), &rows) != nil || len(rows) != 2 || rows[0].Path == rows[1].Path {
		t.Fatal(out.String())
	}
	for i, r := range rows {
		data, e := os.ReadFile(r.Path)
		if e != nil || filepath.Dir(r.Path) != d || string(data) != []string{"one", "two"}[i] {
			t.Fatal(r, e)
		}
	}
	sent := 0
	deliverFiles = func(a *config.Account, v outgoingFiles) (bool, error) {
		sent++
		if a.ID != "b" || len(v.files) != 2 || v.files[1].Name == v.files[0].Name || string(v.files[0].Data) != "one" || len(v.to) != 1 || v.to[0] != "test@example.org" {
			t.Fatal("bad outbound envelope")
		}
		return false, errors.New("unconfirmed")
	}
	args := []string{rows[0].Path, "--to", "test@example.org", "--from", "second@example.org", "--attach", rows[0].Path}
	if e := RunUpload(args); e != nil || sent != 0 {
		t.Fatal("preview sent", e)
	}
	if e := RunUpload(append(args, "--apply")); e == nil || sent != 1 {
		t.Fatal("unexpected retry", e)
	}
	if e := RunUpload(append(args, "missing", "--apply")); e == nil || sent != 1 {
		t.Fatal("sent without file")
	}
	if e := uploadMail([]string{rows[0].Path, rows[0].Path, "--to", "test@example.org"}, session); e != nil || session.upload == nil || session.upload.account != "b" {
		t.Fatal("wrong preview", e)
	}
	if e := os.WriteFile(rows[0].Path, []byte("updated"), 0600); e != nil {
		t.Fatal(e)
	}
	if e := uploadMail([]string{"--apply"}, session); e == nil || sent != 2 {
		t.Fatal("wrong preview delivery", e)
	}
	if e := uploadMail([]string{"--apply"}, session); e == nil || sent != 2 {
		t.Fatal("replayed preview", e)
	}
}
