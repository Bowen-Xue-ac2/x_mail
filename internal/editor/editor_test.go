package editor

import (
	"errors"
	"github.com/Bowen-Xue-ac2/x_work/drafts"
	"github.com/floatpane/matcha/config"
	"os"
	"testing"
)

func TestVimSavesComposerDraft(t *testing.T) {
	for _, fail := range []bool{false, true} {
		s := drafts.Store{Dir: t.TempDir()}
		mail := config.Draft{ID: "test", Subject: "example", AccountID: "me", Body: "old", To: "test@example.invalid"}
		e := drafts.New("mail", mail.AccountID, mail.ID, mail.Subject)
		e.Base = []byte(mail.Body)
		path, err := s.Begin(e, ".md", e.Base)
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("new 中文"), 0600); err != nil {
			t.Fatal(err)
		}
		var saved config.Draft
		msg := finishEditor(s, e, mail, nil, func(d config.Draft) error {
			saved = d
			if fail {
				return errors.New("disk unavailable")
			}
			return nil
		})
		if msg.Saved == fail || (msg.Err != nil) != fail || saved.To != mail.To || saved.Body != "new 中文" || saved.ID != mail.ID {
			t.Fatal("incorrect draft", msg)
		}
		copy, err := s.Load(e.ID)
		if err != nil || string(copy.Body) != saved.Body {
			t.Fatal("no recovery", err)
		}
	}
}
