package app

import (
	"fmt"
	"log"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/floatpane/matcha/fetcher"
	"github.com/floatpane/matcha/internal/fetchcmd"
	"github.com/floatpane/matcha/tui"
)

type previewRead struct {
	view          *tui.FolderInbox
	request, next tui.UpdatePreviewMsg
}

type previewFinished struct {
	read   *previewRead
	result tea.Msg
}

// The UI owns this map. Keep at most one preview in flight per account.
// When several selections arrive, only the most recent still-visible one
// needs another connection. A cached result never waits for the network.
func (m *Model) queuePreview(request tui.UpdatePreviewMsg) tea.Cmd {
	if m.previewReads == nil {
		m.previewReads = make(map[string]*previewRead)
	}
	if current := m.previewReads[request.AccountID]; current != nil {
		current.next = request
		if current.view == m.folderInbox && current.request == request {
			current.next = tui.UpdatePreviewMsg{}
		}
		return nil
	}
	r := &previewRead{view: m.folderInbox, request: request}
	m.previewReads[request.AccountID] = r
	fetch := fetchcmd.FetchPreviewBodyCmd(m.config, request.UID, request.AccountID, request.Folder)
	return func() tea.Msg { return previewFinished{r, fetch()} }
}

type fullRead struct{ view tea.Model }
type fullFinished struct {
	read   *fullRead
	result tea.Msg
}

func (m *Model) readerCmd(fetch tea.Cmd) tea.Cmd {
	r := &fullRead{view: m.current}
	m.opening = r
	return func() tea.Msg { return fullFinished{r, fetch()} }
}

// UI goroutine only. Manual refresh, startup and daemon notifications can
// arrive together. A genuinely new message still needs a trailing read.
func (m *Model) queueFolderRead(folder string, newMail bool) tea.Cmd {
	if _, running := m.folderReads[folder]; running {
		if newMail {
			m.folderReads[folder] = true
		}
		return nil
	}
	if m.folderReads == nil {
		m.folderReads = make(map[string]bool)
	}
	m.folderReads[folder] = false
	return fetchcmd.FetchFolderEmailsCmd(m.config, folder)
}

func displayMessageBody(body, kind string, n int) (string, string) {
	if strings.TrimSpace(body) != "" {
		return body, kind
	}
	if n > 0 {
		return fmt.Sprintf("[No text · %d attachment(s)]", n), "text/plain"
	}
	return "[No text content]", "text/plain"
}

func (m *Model) mailReadError(section string, err error) tea.Cmd {
	kind := fetcher.ReadErrorKind(err)
	log.Printf("%s read failed · %s", section, kind)
	return m.showErrorCmd(section + " · " + kind + " · r refresh")
}
func (m *Model) mailRefreshError(errs map[string]error) tea.Cmd {
	categories := make(map[string]bool)
	for _, err := range errs {
		categories[fetcher.ReadErrorKind(err)] = true
	}
	var names []string
	for name := range categories {
		names = append(names, name)
	}
	sort.Strings(names)
	reason := strings.Join(names, ", ")
	log.Printf("refresh failed · %d account(s) · %s", len(errs), reason)
	return m.showErrorCmd(fmt.Sprintf("Could not refresh %d account(s) · %s · showing cached mail", len(errs), reason))
}
