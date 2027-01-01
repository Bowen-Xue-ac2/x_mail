package cli

import (
	"context"
	"errors"
	"fmt"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/Bowen-Xue-ac2/x_work/transfer"
	"github.com/floatpane/matcha/backend"
	"io"
	"maps"
	"os"
	"strconv"
	"strings"
	"time"
)

type taskOutput struct {
	io.Writer
	upload          *mailPreview
	panel           *desk.Shell
	titles          map[string]string
	account, folder string
}

func (s *taskOutput) remember(items []backend.Email, account, folder string) {
	s.titles = map[string]string{}
	s.account, s.folder = account, folder
	for _, v := range items {
		if v.UID == 0 {
			continue
		}
		title := todo.Clean(v.Subject)
		if title == "" {
			title = "(No subject)"
		}
		s.titles[strconv.FormatUint(uint64(v.UID), 10)] = title
	}
}
func (s *taskOutput) tag(uid string) (string, todo.Origin, error) {
	title, ok := s.titles[uid]
	if !ok || s.account == "" {
		return "", todo.Origin{}, errors.New("fetch first, then todo UID [title]")
	}
	return title, todo.Origin{App: "mail", Space: s.account, Peer: s.folder, Item: uid}, nil
}
func (s *taskOutput) execute(args []string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if s.panel != nil {
		return s.panel.Todo(ctx, args, s.tag)
	}
	b, e := todo.Open()
	if e != nil {
		return e
	}
	snapshot, e := b.Read()
	if e != nil {
		return e
	}
	state, e := b.Execute(ctx, snapshot, args, s.tag)
	if e != nil {
		return e
	}
	fmt.Fprintln(s.Writer, state.List())
	return nil
}
func RunTodo(args []string) error {
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
		fmt.Fprintln(Out, "x_mail todo [list|add TITLE --due tomorrow 09:00|time T01 14:30|done T01|undo|sync] · shell: todo UID [title] · inbox: Ctrl+T / F6 · F8 → e")
		return nil
	}
	return (&taskOutput{Writer: Out}).execute(args)
}
func (s *taskOutput) interactive(run func(string, []string) error) error {
	p := desk.NewShell(false, os.Getenv("NO_COLOR") == "")
	s.panel = p
	s.Writer = &p.Capture
	old := ErrOut
	ErrOut = &p.Capture
	defer func() { ErrOut = old }()
	p.Prompt = func() string { return "x_mail" }
	p.Bookmark = func(line string) func() bool {
		if line == "refresh" {
			return nil
		}
		titles, account, folder := maps.Clone(s.titles), s.account, s.folder
		return func() bool { s.titles, s.account, s.folder = titles, account, folder; return true }
	}
	p.Done = func(line string) bool { return line == "q" || line == "quit" || line == "exit" }
	p.Execute = func(line string) error {
		read := true
		return shellLoop(func() (string, error) {
			if !read {
				return "", io.EOF
			}
			read = false
			return line, nil
		}, run, nil)
	}
	p.Complete = func(head, word string) []string {
		if strings.HasPrefix(head, "download ") && strings.HasSuffix(head, "--out ") {
			return transfer.Paths(word, true)
		}
		if strings.HasPrefix(head, "upload ") && (head == "upload " || strings.HasSuffix(head, "--attach ")) && !strings.HasPrefix(word, "-") {
			return transfer.Paths(word, false)
		}
		values := []string{"fetch", "list", "refresh", "files", "download", "upload", "cancel", "todo", "help", "exit"}
		if head == "todo " {
			values = []string{"add", "sync", "done", "undo", "list"}
		} else if head != "" {
			values = fileOptions(head, []string{"INBOX", "--from", "--limit", "--offset", "--cached"})
		}
		out := []string{}
		for _, v := range values {
			if strings.HasPrefix(v, word) {
				out = append(out, v)
			}
		}
		return out
	}
	fmt.Fprintln(s.Writer, shellUsage)
	return p.Run()
}
