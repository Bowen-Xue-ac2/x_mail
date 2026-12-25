package app

import (
	"github.com/floatpane/matcha/tui"
	"os"
	"path/filepath"
	"testing"
)

func TestVimSavesComposerNoExitOnDiskError(t *testing.T) {
	useFreshHome(t)
	m := newConfiguredModel(t)
	home := t.TempDir()
	t.Setenv("USERPROFILE", home)
	t.Setenv("HOME", home)
	if err := os.WriteFile(filepath.Join(home, ".cache"), []byte("blocked"), 0600); err != nil {
		t.Fatal(err)
	}
	c := tui.NewComposerWithAccounts(m.config.Accounts, "acct", "me@example.invalid", "title", "written body", true)
	m.current = c
	if m.quit() == nil || m.quitting || m.current != c || c.GetBody() != "written body" {
		t.Fatal("lost unsaved message on quit")
	}
}
