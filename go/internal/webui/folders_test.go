package webui

import (
	"database/sql"
	"testing"

	"github.com/skodak/sloppator/go/internal/store"
)

// A folder counts what is new in it alone, for when it is open in the tree, and with all below, for
// when it is folded.
func TestFolderCounts(t *testing.T) {
	f := func(id, parent int64) store.Folder {
		return store.Folder{ID: id, ParentID: sql.NullInt64{Int64: parent, Valid: parent != 0}}
	}
	rows := flattenFolders([]store.Folder{f(1, 0), f(2, 1), f(3, 2), f(4, 0)},
		map[int64]store.FolderCounts{1: {Unseen: 1}, 3: {Unseen: 5}}, 0)
	want := []struct {
		id         int64
		own, total int
		kids       bool
	}{{1, 1, 6, true}, {2, 0, 5, true}, {3, 5, 5, false}, {4, 0, 0, false}}
	if len(rows) != len(want) {
		t.Fatalf("%d rows", len(rows))
	}
	for i, w := range want {
		if r := rows[i]; r.ID != w.id || r.Own != w.own || r.Unseen != w.total || r.Kids != w.kids {
			t.Errorf("row %d: %+v, want %+v", i, r, w)
		}
	}
}
