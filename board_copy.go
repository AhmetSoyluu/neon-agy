package main

import (
	"errors"
	"fmt"
	"path/filepath"
)

// boardFormat goes up when a version adds fields to jobs or to the board. An
// open session of an older version drops every field that it does not know, in
// all jobs, each time it saves. A board with a lower number was saved by one.
// Each format keeps its own copy, so an older version cannot thin it out.
const boardFormat = 1

var errBadRecord = errors.New("şifreli kayıt okunamadı")

type newerFields struct {
	Key string
	codeRecord
	mediaRecord
	readRecord
	checkRecord
	Refused []refusedFile `json:",omitempty"`
	Clipped []int         `json:",omitempty"` // places in Evidence
}

type boardCopy struct {
	InputFolders, ToolFolders []string
	Jobs                      map[string]newerFields
}

func (a *App) boardCopyPath() string {
	return filepath.Join(a.root, "studio-copy", fmt.Sprintf("%s-%d.bin", projectHash(a.boardProject()), boardFormat))
}

// restoreNewer puts back what an older process dropped.
func (a *App) restoreNewer(b *board) error {
	if b.Format >= boardFormat {
		return nil
	}
	var c boardCopy
	if err := loadPrivate(a.boardCopyPath(), &c); errors.Is(err, errBadRecord) {
		return nil // a damaged copy must not lock the project
	} else if err != nil {
		return err
	}
	b.InputFolders, b.ToolFolders = c.InputFolders, c.ToolFolders
	for i := range b.Tasks {
		d := b.Tasks[i].Delegate
		if d == nil {
			continue
		}
		// The key tells a job from a later one with the same number.
		n, ok := c.Jobs[b.Tasks[i].ID]
		if !ok || n.Key != d.Key {
			continue
		}
		d.codeRecord, d.mediaRecord, d.readRecord, d.checkRecord = n.codeRecord, n.mediaRecord, n.readRecord, n.checkRecord
		if d.Coverage != nil {
			d.Coverage.Refused = n.Refused
		}
		for _, k := range n.Clipped {
			if k < len(d.Evidence) {
				d.Evidence[k].Clipped = true
			}
		}
	}
	return nil
}

// saveBoard writes the copy first. After a crash between the two, the board
// on disk is still the earlier one and does not need the copy.
func (a *App) saveBoard(b board) error {
	b.Format = boardFormat
	c := boardCopy{b.InputFolders, b.ToolFolders, map[string]newerFields{}}
	for _, t := range b.Tasks {
		d := t.Delegate
		if d == nil {
			continue
		}
		n := newerFields{Key: d.Key, codeRecord: d.codeRecord, mediaRecord: d.mediaRecord, readRecord: d.readRecord, checkRecord: d.checkRecord}
		if d.Coverage != nil {
			n.Refused = d.Coverage.Refused
		}
		for k, e := range d.Evidence {
			if e.Clipped {
				n.Clipped = append(n.Clipped, k)
			}
		}
		c.Jobs[t.ID] = n
	}
	if err := savePrivate(a.boardCopyPath(), c); err != nil {
		return err
	}
	return savePrivate(a.boardPath(), b)
}
