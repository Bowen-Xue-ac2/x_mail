package editor

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/drafts"
	"github.com/floatpane/matcha/config"
	"github.com/floatpane/matcha/tui"
)

func editorCommand() ([]string, error) {
	for _, key := range []string{"EDITOR", "VISUAL"} {
		v := strings.TrimSpace(os.Getenv(key))
		if v == "" {
			continue
		}
		if f, err := os.Stat(v); err == nil && !f.IsDir() {
			return []string{v}, nil
		}
		if v[0] == '"' {
			exe, tail, ok := strings.Cut(v[1:], "\"")
			if !ok || exe == "" {
				return nil, fmt.Errorf("invalid %s", key)
			}
			return append([]string{exe}, strings.Fields(tail)...), nil
		}
		return strings.Fields(v), nil
	}
	return drafts.Vim()
}

func editorError(err error) tea.Cmd { return func() tea.Msg { return tui.EditorFinishedMsg{Err: err} } }

// OpenExternalEditor checkpoints the message before handing the terminal to Vim.
// Returning from Vim saves to local Drafts. No send action is triggered here.
func OpenExternalEditor(mail config.Draft) tea.Cmd {
	parts, err := editorCommand()
	if err != nil {
		return editorError(err)
	}
	store, err := drafts.Local()
	if err != nil {
		return editorError(err)
	}
	e := drafts.New("mail", mail.AccountID, mail.ID, mail.Subject)
	e.Base = []byte(mail.Body)
	path, err := store.Begin(e, ".md", e.Base)
	if err != nil {
		return editorError(err)
	}
	cmd := exec.Command(parts[0], append(parts[1:], path)...)
	return tea.ExecProcess(cmd, func(runErr error) tea.Msg {
		return finishEditor(store, e, mail, runErr, config.SaveDraft)
	})
}
func finishEditor(s drafts.Store, e *drafts.Entry, mail config.Draft, runErr error, save func(config.Draft) error) tui.EditorFinishedMsg {
	result := tui.EditorFinishedMsg{DraftID: mail.ID, CopyID: e.ID}
	if err := s.Finish(e); err != nil {
		result.Err = fmt.Errorf("local copy %s · %w", e.ID, err)
		return result
	}
	if runErr != nil {
		result.Err = fmt.Errorf("local copy %s · %w", e.ID, runErr)
		return result
	}
	if !utf8.Valid(e.Body) {
		result.Err = fmt.Errorf("invalid UTF-8 · x_work drafts export %s mail.md", e.ID)
		return result
	}
	result.Body = strings.ReplaceAll(strings.TrimPrefix(string(e.Body), "\ufeff"), "\r\n", "\n")
	if bytes.Equal(e.Base, e.Body) {
		_ = s.Drop(e.ID)
		result.CopyID = ""
		return result
	}
	mail.Body = result.Body
	if err := save(mail); err != nil {
		result.Err = fmt.Errorf("Drafts failed · local copy %s · %w", e.ID, err)
		return result
	}
	result.Saved = true
	return result
}
