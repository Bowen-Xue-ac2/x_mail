package fetcher

import (
	"errors"
	"strings"

	"github.com/emersion/go-imap/v2"
	"github.com/emersion/go-imap/v2/imapclient"
	"github.com/floatpane/matcha/config"
)

var (
	ErrSelectionChanged = errors.New("Selection changed · refresh and select again")
	ErrNoSafeMove       = errors.New("Server lacks safe MOVE · nothing moved")
	ErrCopyUnconfirmed  = errors.New("Trash copy unconfirmed · originals retained · check both folders")
	ErrMoveIncomplete   = errors.New("Trash copy confirmed · check originals before retrying")
)

// MoveSelection verifies the selected messages and moves only those UIDs on
// the same connection. Older daemons may emulate MOVE with a mailbox-wide
// EXPUNGE, so only non-IMAP providers use the existing provider callback here.
func MoveSelection(a *config.Account, source, trash string, selected []Email, other func(string, []uint32, string, string) error) error {
	if a == nil || a.ID == "" || len(selected) == 0 || source == "" || trash == "" || strings.EqualFold(source, trash) {
		return ErrSelectionChanged
	}
	want := make(map[uint32]Email, len(selected))
	ids := make([]uint32, 0, len(selected))
	for _, e := range selected {
		if e.UID == 0 || e.AccountID != a.ID || want[e.UID].UID != 0 {
			return ErrSelectionChanged
		}
		want[e.UID] = e
		ids = append(ids, e.UID)
	}
	if hasBackendProvider(a) {
		return other(a.ID, ids, source, trash)
	}
	state, _ := config.LoadFolderSyncState(source, a.ID)
	c, err := connect(a)
	if err != nil {
		return err
	}
	defer c.Close()
	return moveCheckedUIDs(c, source, trash, state.UIDValidity, want, uidsToUIDSet(ids))
}

func moveCheckedUIDs(c *imapclient.Client, source, trash string, validity uint32, want map[uint32]Email, set imap.UIDSet) error {
	if !c.Caps().Has(imap.CapMove) && !c.Caps().Has(imap.CapUIDPlus) {
		return ErrNoSafeMove
	}
	sel, err := c.Select(source, nil).Wait()
	if err != nil {
		return err
	}
	if validity != 0 && validity != sel.UIDValidity {
		return ErrSelectionChanged
	}
	rows, err := c.Fetch(set, &imap.FetchOptions{UID: true, Envelope: true}).Collect()
	if err != nil {
		return err
	}
	for _, row := range rows {
		uid := uint32(row.UID)
		old, ok := want[uid]
		env := row.Envelope
		if !ok || env == nil || env.MessageID != old.MessageID ||
			(old.MessageID == "" && (validity == 0 || !old.Date.Equal(env.Date) || old.Subject != decodeHeader(env.Subject))) {
			return ErrSelectionChanged
		}
		delete(want, uid)
	}
	if len(want) != 0 {
		return ErrSelectionChanged
	}
	if c.Caps().Has(imap.CapMove) {
		_, err = c.Move(set, trash).Wait()
		return err
	}
	if !c.Caps().Has(imap.CapUIDPlus) {
		return ErrNoSafeMove
	}
	// RFC 4315: wait for the exact COPYUID receipt *before* touching the
	// originals. Never pipeline these requests or expunge the whole mailbox.
	copied, err := c.Copy(set, trash).Wait()
	if err != nil || copied.UIDValidity == 0 || !sameCopies(set, copied.SourceUIDs, copied.DestUIDs) {
		return ErrCopyUnconfirmed
	}
	flags := &imap.StoreFlags{Op: imap.StoreFlagsAdd, Silent: true, Flags: []imap.Flag{imap.FlagDeleted}}
	if err = c.Store(set, flags, nil).Close(); err != nil {
		return ErrMoveIncomplete
	}
	if err = c.UIDExpunge(set).Close(); err != nil {
		return ErrMoveIncomplete
	}
	return nil
}

// Count ranges without expanding an untrusted COPYUID response in memory.
func sameCopies(set, source, dest imap.UIDSet) bool {
	if len(set) == 0 || set.Dynamic() || source.Dynamic() || dest.Dynamic() {
		return false
	}
	normalize := func(s imap.UIDSet) (string, uint64) {
		var canon imap.UIDSet
		for _, r := range s {
			canon.AddRange(r.Start, r.Stop)
		}
		var count uint64
		for _, r := range canon {
			count += uint64(r.Stop) - uint64(r.Start) + 1
		}
		return canon.String(), count
	}
	src, n := normalize(source)
	_, d := normalize(dest)
	return set.String() == src && n == d && n > 0
}
