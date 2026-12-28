package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/Bowen-Xue-ac2/x_work/desk"
	"github.com/Bowen-Xue-ac2/x_work/todo"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/tui"
)

// Keep the mailbox model and its coordinates independent from the rail.
type mailHost struct {
	base                *Model
	rail                *desk.Rail
	width, height, left int
	posting             bool
	returnHome          bool
	navigation          string
	message             string
	updated             time.Time
}

func WithTodo(m *Model) tea.Model {
	if os.Getenv("X_WORK_PLAIN") == "1" {
		return m
	}
	return &mailHost{base: m, rail: desk.NewRail(false, false)}
}
func (m *mailHost) Init() tea.Cmd { return tea.Batch(m.base.Init(), m.rail.Init()) }

type mailTask struct {
	state todo.Snapshot
	err   error
	added bool
}

func mailSource(v fetcher.Email, folder string) (string, todo.Origin, error) {
	if v.UID == 0 || v.AccountID == "" {
		return "", todo.Origin{}, errors.New("请选择带账号的邮件")
	}
	title := todo.Clean(v.Subject)
	if title == "" {
		title = "(No subject)"
	}
	if folder == "" {
		folder = "INBOX"
	}
	return title, todo.Origin{App: "mail", Space: v.AccountID, Peer: folder, Item: strconv.FormatUint(uint64(v.UID), 10)}, nil
}
func (m *mailHost) selection() (string, todo.Origin, error) {
	var v *fetcher.Email
	folder := "INBOX"
	switch screen := m.base.current.(type) {
	case *tui.FolderInbox:
		if screen.GetInbox() != nil && !screen.IsJumpFilterActive() && !screen.GetInbox().IsSearchOverlayOpen() {
			v = screen.GetInbox().GetSelectedEmail()
			folder = screen.GetCurrentFolder()
		}
	case *tui.Inbox:
		if !screen.IsSearchOverlayOpen() {
			v = screen.GetSelectedEmail()
		}
	case *tui.EmailView:
		item := screen.GetEmail()
		if item.AccountID == "" {
			item.AccountID = screen.GetAccountID()
		}
		v = &item
		if m.base.folderInbox != nil {
			folder = m.base.folderInbox.GetCurrentFolder()
		}
	}
	if v == nil {
		return "", todo.Origin{}, errors.New("请先选中一封邮件")
	}
	return mailSource(*v, folder)
}
func (m *mailHost) notice(v string) { m.updated = time.Now(); m.message = todo.Clean(v) }
func ReturnToWork(ui tea.Model) error {
	if h, ok := ui.(*mailHost); ok && h.returnHome {
		return desk.ReturnHome(false, os.Getenv("NO_COLOR") != "")
	}
	return nil
}
func (m *mailHost) navigate(where desk.Route) tea.Cmd {
	if m.posting {
		m.notice("请等待 Todoist 确认")
		return nil
	}
	if where == desk.Parent {
		switch m.base.current.(type) {
		case tui.Choice:
		case *tui.EmailView:
			_, cmd := m.base.Update(tui.BackToInboxMsg{})
			return cmd
		default:
			_, cmd := m.base.Update(tea.KeyPressMsg{Code: tea.KeyEscape})
			return cmd
		}
	}
	m.returnHome = true
	return m.base.requestQuit()
}
func (m *mailHost) navigationKey(key string) (tea.Cmd, bool) {
	if m.navigation == "" {
		if key != ":" && key != "c" {
			return nil, false
		}
		if !quitKeyAllowed(m.base.current) && (key == "c" || !cancelKeyAllowed(m.base.current)) {
			return nil, false
		}
		switch v := m.base.current.(type) {
		case *tui.Inbox:
			if v.IsSearchActive() || v.IsFilterActive() || v.IsSearchOverlayOpen() {
				return nil, false
			}
		case *tui.FolderInbox:
			if v.IsJumpFilterActive() || v.GetInbox() != nil && (v.GetInbox().IsSearchActive() || v.GetInbox().IsFilterActive() || v.GetInbox().IsSearchOverlayOpen()) {
				return nil, false
			}
		}
		switch m.base.current.(type) {
		case *tui.Composer, *tui.Login, *tui.FilePicker, *tui.PasswordPrompt:
			return nil, false
		}
		if getCurrentComposer(m.base.current) != nil {
			return nil, false
		}
		m.navigation = key
		return nil, true
	}
	switch key {
	case "esc", "ctrl+c":
		m.navigation = ""
	case "backspace":
		m.navigation = m.navigation[:len(m.navigation)-1]
	case "enter":
		line := m.navigation
		m.navigation = ""
		if line == "c" {
			_, cmd := m.base.Update(tea.KeyPressMsg{Code: 'c', Text: "c"})
			return cmd, true
		}
		if dest := desk.Navigate(line); dest != desk.Stay {
			return m.navigate(dest), true
		}
		m.notice("cd ..  ·  cd home")
	default:
		if key == "space" {
			key = " "
		}
		if len(key) == 1 && strings.Contains("cd.home ", key) && len(m.navigation) < 20 {
			m.navigation += key
		}
	}
	return nil, true
}
func (m *mailHost) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if c, ok := m.rail.Handle(msg); ok {
		return m, c
	}
	_, locked := m.base.current.(*tui.PasswordPrompt)
	locked = locked || m.base.batch != nil
	if !locked && m.rail.TaskInput(msg, m.width, m.height, nil) {
		return m, nil
	}
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = v.Width, v.Height
		m.left, _ = desk.Columns(m.width)
		v.Width = m.left
		msg = v
	case mailTask:
		m.posting = false
		if x, ok := v.err.(*exec.ExitError); ok && x.ExitCode() == 75 {
			return m, m.navigate(desk.Home)
		}
		if v.err != nil {
			m.notice(v.err.Error())
			return m, nil
		}
		if v.added {
			m.rail.State = v.state
			m.rail.Alert = ""
			m.notice("✓ 已标为 Todoist 待办")
			return m, nil
		}
		return m, m.rail.Refresh(true)
	case tea.MouseClickMsg:
		if v.X >= m.left && m.left > 0 {
			return m, nil
		}
	case tea.MouseWheelMsg:
		if v.X >= m.left && m.left > 0 {
			return m, nil
		}
	case tea.KeyPressMsg:
		if !locked && m.base.palette != nil && !m.base.palette.IsOpen() {
			if cmd, ok := m.navigationKey(v.String()); ok {
				return m, cmd
			}
			switch v.String() {
			case "ctrl+t":
				switch m.base.current.(type) {
				case *tui.Inbox, *tui.FolderInbox, *tui.EmailView:
					if m.posting {
						return m, nil
					}
					title, origin, e := m.selection()
					if e != nil {
						m.notice(e.Error())
						return m, nil
					}
					b := m.rail.Board
					if b == nil {
						m.notice(todo.ErrLogin.Error())
						return m, nil
					}
					m.posting = true
					return m, func() tea.Msg {
						ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
						defer cancel()
						snapshot, err := b.Add(ctx, title, origin)
						return mailTask{snapshot, err, true}
					}
				}
			case "f6":
				target := filepath.Join(os.Getenv("LOCALAPPDATA"), "Programs", "X_work", "x_todo.exe")
				if _, e := os.Stat(target); e != nil {
					m.notice("x_todo 未安装")
					return m, nil
				}
				c := exec.Command(target)
				c.Env = append(os.Environ(), "X_WORK_PICKER=nested")
				return m, tea.ExecProcess(c, func(e error) tea.Msg { return mailTask{err: e} })
			}
		}
	}
	_, cmd := m.base.Update(msg)
	return m, cmd
}
func (m *mailHost) View() tea.View {
	v := m.base.View()
	if m.width < 1 || m.height < 1 {
		return v
	}
	_, locked := m.base.current.(*tui.PasswordPrompt)
	if locked {
		return v
	}
	color := os.Getenv("NO_COLOR") == ""
	if overlay, ok := m.rail.TaskView(m.width, m.height, color); ok {
		return overlay
	}
	left, right := desk.Columns(m.width)
	body := strings.Split(v.Content, "\n")
	hint := "F8 详情 · F6 待办 · cd .."
	if m.navigation != "" {
		hint = "› " + m.navigation + "▏  Enter"
	} else if m.posting {
		hint = "Todoist…"
	} else if time.Since(m.updated) < 8*time.Second {
		hint = m.message
	}
	if right == 0 {
		if m.navigation != "" || m.posting || time.Since(m.updated) < 8*time.Second {
			body[len(body)-1] = desk.Fit(hint, left)
			v.Content = strings.Join(body, "\n")
		}
		return v
	}
	rows := m.rail.Rows(right, m.height, color)
	if len(rows) > 4 {
		rows[len(rows)-2] = desk.Fit(desk.Paint(color, "38;5;221", hint), right)
		rows[len(rows)-1] = desk.Fit(fmt.Sprintf("X_WORK β · %d open", len(m.rail.State.Items)), right)
	}
	for i := range rows {
		text := ""
		if i < len(body) {
			text = body[i]
		}
		rows[i] = desk.Fit(text, left) + " " + desk.Paint(color, "38;5;239", "│") + " " + rows[i]
	}
	v.Content = strings.Join(rows, "\n")
	v.MouseMode = tea.MouseModeCellMotion
	return v
}
