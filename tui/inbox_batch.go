package tui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"slices"
)

// Carry a snapshot, never row indices that a later refresh might reuse.
type InboxBatchMsg struct {
	FolderName string
	Emails     []fetcher.Email
	Trash      bool
}

func (m *Inbox) HasSelection() bool { return m != nil && m.visualMode }
func (m *Inbox) ClearSelection()    { m.exitVisualMode() }

func pickWarning(s string) tea.Cmd { return func() tea.Msg { return NotifyMsg{Message: s} } }

func (m *Inbox) togglePickedEmail() tea.Cmd {
	v, ok := m.list.SelectedItem().(item)
	if !ok || v.uid == 0 || v.accountID == "" {
		return pickWarning("Select a message in one account")
	}
	if !m.visualMode {
		m.toggleVisualMode()
		m.pickIndividually = true
		return nil
	}
	if m.pickAccount != v.accountID {
		return pickWarning("One mailbox per selection · Esc clears")
	}
	m.pickIndividually = true
	if m.isPicked(v) {
		delete(m.selectedUIDs, v.uid)
		m.selectionOrder = slices.DeleteFunc(m.selectionOrder, func(u uint32) bool { return u == v.uid })
		if len(m.selectedUIDs) == 0 {
			m.exitVisualMode()
		}
	} else {
		m.selectionOrder = append(m.selectionOrder, v.uid)
		m.selectedUIDs[v.uid] = v.accountID
	}
	return nil
}

func (m *Inbox) reviewSelection(trash bool) tea.Cmd {
	if !m.visualMode || len(m.selectedUIDs) == 0 || m.pickAccount == "" {
		return pickWarning("Space to select messages first")
	}
	byUID := make(map[uint32]fetcher.Email, len(m.selectedUIDs))
	for _, row := range m.list.VisibleItems() {
		v, ok := row.(item)
		if !ok || !m.isPicked(v) || v.accountID != m.pickAccount {
			continue
		}
		if e := m.GetEmailAtIndex(v.originalIndex); e != nil && e.UID == v.uid && e.AccountID == v.accountID {
			byUID[v.uid] = *e
		}
	}
	b := InboxBatchMsg{FolderName: m.folderName, Trash: trash}
	for _, uid := range m.selectionOrder {
		e, ok := byUID[uid]
		if !ok || uid == 0 {
			return pickWarning("Selection changed · Esc and select again")
		}
		b.Emails = append(b.Emails, e)
		delete(byUID, uid)
	}
	if len(b.Emails) != len(m.selectedUIDs) {
		return pickWarning("Selection changed · Esc and select again")
	}
	return func() tea.Msg { return b }
}
