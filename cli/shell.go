package cli

import (
	"bufio"
	"encoding/csv"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/Bowen-Xue-ac2/x_work/transfer"
	"golang.org/x/term"
)

const shellUsage = "x_mail shell  ·  fetch [folder] [--cached] [--limit N] [--offset N]  ·  refresh [folder]  ·  todo UID [title]  ·  exit\n" + fileUsage

// RunShell keeps the mailbox and task commands separate from the inbox.
// No configuration, daemon, or account is touched until a mailbox command runs.
func RunShell(args []string) error {
	if len(args) == 1 && (args[0] == "--help" || args[0] == "-h") {
		fprintln(Out, shellUsage)
		return nil
	}
	if len(args) != 0 {
		return errors.New("usage: x_mail shell")
	}
	session := &taskOutput{Writer: Out}
	previous := Out
	Out = session
	defer func() { Out = previous }()
	run := func(command string, args []string) error {
		if command != "upload" {
			session.upload = nil
		}
		switch command {
		case "cancel":
			fprintln(Out, "Attachment preview cleared")
			return nil
		case "todo":
			return session.execute(args)
		case "files", "attachments", "download":
			return mailFiles(command == "download", args, session)
		case "upload":
			return uploadMail(args, session)
		case "list":
			return RunList(args)
		case "fetch":
			return RunFetch(args)
		case "refresh":
			return RunRefresh(args)
		case "help":
			fprintln(Out, shellUsage)
			return nil
		default:
			return errors.New("try fetch, files, download, upload, todo, help or exit")
		}
	}
	fd := int(os.Stdin.Fd())
	if !term.IsTerminal(fd) || !term.IsTerminal(int(os.Stdout.Fd())) {
		input := bufio.NewScanner(os.Stdin)
		return shellLoop(func() (string, error) {
			if input.Scan() {
				return input.Text(), nil
			}
			if err := input.Err(); err != nil {
				return "", err
			}
			return "", io.EOF
		}, run, nil)
	}
	if os.Getenv("X_WORK_PLAIN") != "1" {
		return session.interactive(run)
	}
	label := "x_mail > "
	if _, plain := os.LookupEnv("NO_COLOR"); !plain && os.Getenv("TERM") != "dumb" {
		label = "\x1b[38;5;81mx_mail\x1b[38;5;221m > \x1b[0m"
	}
	fprintln(Out, shellUsage)
	t := term.NewTerminal(struct {
		io.Reader
		io.Writer
	}{os.Stdin, Out}, label)
	t.AutoCompleteCallback = completeMailbox
	return shellLoop(func() (string, error) {
		if w, h, err := term.GetSize(fd); err == nil && w > 0 && h > 0 {
			_ = t.SetSize(w, h)
		}
		state, err := term.MakeRaw(fd)
		if err != nil {
			return "", err
		}
		defer func() { _ = term.Restore(fd, state) }()
		return t.ReadLine()
	}, run, ErrOut)
}

func completeMailbox(line string, pos int, key rune) (string, int, bool) {
	if key != '\t' || pos != len(line) {
		return "", 0, false
	}
	start := strings.LastIndexByte(line, ' ') + 1
	choices := []string{"fetch", "list", "refresh", "files", "download", "upload", "todo", "help", "exit"}
	if start > 0 {
		choices = []string{"INBOX", "--from", "--json", "--help"}
		if !strings.HasPrefix(line, "refresh ") {
			choices = append(choices, "--limit", "--offset", "--cached")
		}
		choices = fileOptions(line, choices)
	}
	match := ""
	for _, s := range choices {
		if strings.HasPrefix(strings.ToLower(s), strings.ToLower(line[start:])) {
			if match != "" {
				return "", 0, false
			}
			match = s
		}
	}
	if match == "" {
		return "", 0, false
	}
	line = line[:start] + match + " "
	return line, len(line), true
}

// Piped scripts stop on the first failure. Interactive sessions remain usable.
func shellLoop(read func() (string, error), run func(string, []string) error, stderr io.Writer) error {
	for {
		line, err := read()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		line = strings.TrimSpace(line)
		switch line {
		case "q", "quit", "exit":
			return nil
		case "":
			continue
		}
		r := csv.NewReader(strings.NewReader(line))
		r.Comma = ' '
		r.TrimLeadingSpace = true
		args, err := r.Read()
		if command, _, _ := strings.Cut(line, " "); command == "files" || command == "attachments" || command == "download" || command == "upload" {
			args, err = transfer.Words(line)
		}
		if err == nil && len(args) > 0 {
			err = run(args[0], args[1:])
		}
		if err != nil {
			if stderr == nil {
				return err
			}
			fmt.Fprintln(stderr, sanitizeTextForTable(err.Error()))
		}
	}
}
