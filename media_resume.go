package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
)

// Keep only validated observations on the encrypted project board. Prepared
// clips, source media and plaintext scratch files never go into the board.
type mediaProgress struct {
	Key   string                     `json:"key"`
	Parts map[string]json.RawMessage `json:"parts"`
}

func (d *delegation) segmentedMedia() bool {
	return d != nil && d.Mode == "media" && (d.Kind == "video" || d.Kind == "audio")
}

func (d *delegation) prepareResume(dir string) error {
	if d.MediaProgress == nil {
		return nil
	}
	raw, err := json.Marshal(d.MediaProgress)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "neon-checkpoints.json"), raw, 0600)
}

// A record is flushed before the reader starts the next slice. The JSON
// report may be pretty printed, so only consume lines with our exact marker.
type mediaStream struct {
	index           int
	app             *App
	id              string
	pending, report bytes.Buffer
	validationErr   error
}

func (s *mediaStream) Write(p []byte) (n int, err error) {
	// A rejected checkpoint closes the pipe. Preserve the validation cause
	// instead of reporting the reader's subsequent broken-pipe exit.
	defer func() {
		if err != nil && s.validationErr == nil {
			s.validationErr = err
		}
	}()
	n = len(p)
	for len(p) > 0 {
		line, rest, cut := bytes.Cut(p, []byte("\n"))
		if s.pending.Len()+len(line) > 4<<20 {
			return 0, errors.New("medya satırı 4 MiB sınırını aşıyor [report_size]")
		}
		s.pending.Write(line)
		if !cut {
			break
		}
		if data, ok := bytes.CutPrefix(s.pending.Bytes(), []byte("NEON_CHECKPOINT ")); ok {
			if err := s.save(data); err != nil {
				return 0, err
			}
		} else {
			if s.report.Len()+s.pending.Len() > 8<<20 {
				return 0, errors.New("medya akışı 8 MiB sınırını aşıyor [report_size]")
			}
			s.report.Write(s.pending.Bytes())
			s.report.WriteByte('\n')
		}
		s.pending.Reset()
		p = rest
	}
	return n, nil
}

func (s *mediaStream) save(data []byte) error {
	var ev struct {
		Key            string
		No, Start, End int
		Record         json.RawMessage
	}
	var chunk mediaChunk
	invalid := errors.New("medya dilimi için geçerli okuma kanıtı yok")
	if json.Unmarshal(data, &ev) != nil || len(ev.Key) != 64 || ev.No < 1 || ev.No > maxCallLimit || json.Unmarshal(ev.Record, &chunk) != nil {
		return invalid
	}
	if len(ev.Record) > maxMCPReport {
		return errors.New("medya dilimi 2 MiB sınırını aşıyor [report_size]")
	}
	chunk.Proof.Start, chunk.Proof.End, chunk.Range = ev.Start, ev.End, "verified"
	if !chunk.valid("video") {
		return invalid
	}
	if checkMCPContent("medya dilimi", string(ev.Record)) != nil {
		// Do not store it. The final report still goes through the filter and
		// loses only the matching lines, not the whole paid job.
		return nil
	}
	return s.app.alter(func(b *board) error {
		t := b.find(s.id)
		if t == nil || t.Owner == "" || !t.Delegate.segmentedMedia() {
			return errors.New("medya devri kapandı")
		}
		d := t.Delegate
		if e := d.allowed(b); e != nil {
			return e
		}
		if d.Kind == "audio" && chunk.Proof.Silent {
			return invalid
		}
		progress := d.MediaProgress
		if s.index > 0 {
			if d.OtherProgress == nil {
				d.OtherProgress = map[int]*mediaProgress{}
			}
			progress = d.OtherProgress[s.index]
		}
		if progress == nil {
			progress = &mediaProgress{Key: ev.Key, Parts: map[string]json.RawMessage{}}
			if s.index > 0 {
				d.OtherProgress[s.index] = progress
			} else {
				d.MediaProgress = progress
			}
		}
		key := strconv.Itoa(ev.No)
		if progress.Key != ev.Key || progress.Parts == nil || len(progress.Parts) >= t.ModelCalls || len(progress.Parts[key]) != 0 {
			return invalid
		}
		size := len(ev.Record)
		for _, part := range progress.Parts {
			size += len(part)
		}
		if size > maxMCPReport {
			return errors.New("medya kaydı 2 MiB sınırını aşıyor [report_size]")
		}
		progress.Parts[key] = ev.Record
		return nil
	})
}
