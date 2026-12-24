package app

import (
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
	"testing"
)

func TestMailTodoOrigin(t *testing.T) {
	email := fetcher.Email{UID: 25, AccountID: "one", Subject: "Follow up", Body: "private", From: "private@example.invalid"}
	title, a, e := mailSource(email, "INBOX")
	if e != nil || title != email.Subject || a.Item != "25" || a.URL != "" {
		t.Fatal("wrong source")
	}
	_, b, _ := mailSource(email, "Sent")
	if a.Key() == b.Key() {
		t.Fatal("UID collision across folders")
	}
	email.AccountID = ""
	if _, _, e = mailSource(email, "INBOX"); e == nil {
		t.Fatal("ambiguous source")
	}
}

func TestMailTodoNavigation(t *testing.T) {
	h := mailHost{base: &Model{current: tui.Choice{}}}
	for _, key := range []string{"c", "d", "space", ".", "."} {
		if _, ok := h.navigationKey(key); !ok {
			t.Fatal(key)
		}
	}
	if h.navigation != "cd .." {
		t.Fatal(h.navigation)
	}
	h.navigationKey("esc")
	if h.navigation != "" || h.returnHome {
		t.Fatal("cancel")
	}
	h.base.current = &tui.Composer{}
	for _, key := range []string{"c", ":"} {
		if _, ok := h.navigationKey(key); ok {
			t.Fatal("typing intercepted")
		}
	}
}
