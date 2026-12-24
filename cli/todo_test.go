package cli

import (
	"bytes"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/floatpane/matcha/backend"
	"strings"
	"testing"
)

func TestMailTodoSnapshot(t *testing.T) {
	out := &taskOutput{panel: desk.NewShell(true, false), Writer: &bytes.Buffer{}}
	out.remember([]backend.Email{{UID: 27, Subject: "Review notes", From: "private@example.invalid"}}, "first", "INBOX")
	if e := out.execute([]string{"27"}); e != nil {
		t.Fatal(e)
	}
	snapshot, _ := out.panel.Rail.Board.Read()
	if len(snapshot.Items) != 3 || strings.Contains(snapshot.List(), "private") || !strings.Contains(snapshot.List(), "Review notes") {
		t.Fatal("unexpected task content")
	}
	out.remember([]backend.Email{{UID: 28, Subject: "Different"}}, "second", "Sent")
	if _, _, e := out.tag("27"); e == nil {
		t.Fatal("outdated UID")
	}
}
