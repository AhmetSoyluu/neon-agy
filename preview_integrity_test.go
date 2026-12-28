package main

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCapturePublicationRequiresCompletePNG(t *testing.T) {
	src := filepath.Join(t.TempDir(), "render.png")
	folder := t.TempDir()
	dst := filepath.Join(folder, "mobil.png")
	size := previewSize{name: "mobil", w: 390, h: 844}
	img := image.NewRGBA(image.Rect(0, 0, size.w, size.h))
	var b bytes.Buffer
	mustApply(t, png.Encode(&b, img))
	raw := b.Bytes()
	truncated := raw[:len(raw)-12]
	if _, e := png.DecodeConfig(bytes.NewReader(truncated)); e != nil {
		t.Fatal("expected seemingly valid PNG header", e)
	}
	mustApply(t, os.WriteFile(src, truncated, 0600))
	mustApply(t, os.WriteFile(dst, []byte("older capture"), 0600))
	if publishCapture(src, dst, size) == nil {
		t.Fatal("accepted truncated PNG")
	}
	if data, e := os.ReadFile(dst); e != nil || string(data) != "older capture" {
		t.Fatal("old file destroyed", e)
	}
	mustApply(t, os.WriteFile(src, raw, 0600))
	wrong := size
	wrong.w++
	if publishCapture(src, dst, wrong) == nil {
		t.Fatal("wrong viewport published")
	}
	mustApply(t, publishCapture(src, dst, size))
	for _, p := range []string{src, dst} {
		if data, e := os.ReadFile(p); e != nil || !bytes.Equal(raw, data) {
			t.Fatal("must transfer without moving the source across drives", e)
		}
	}
	files, e := os.ReadDir(folder)
	if e != nil || len(files) != 1 {
		t.Fatal("left partial screenshot", files, e)
	}
}

func TestPreviewCleanupHandlesReleasingWindowsFiles(t *testing.T) {
	base := t.TempDir()
	dir, owner := previewFixtureDirectory(t, base)
	sub := filepath.Join(dir, "mobil")
	mustApply(t, os.Mkdir(sub, 0700))
	file, err := os.Create(filepath.Join(sub, "CrashpadMetrics-active.pma"))
	mustApply(t, err)
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(200 * time.Millisecond)
		file.Close()
	}()
	e := removePreviewProfile(dir, owner)
	<-done
	mustApply(t, e)
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("temporary profile survived delayed release", err)
	}
	mustApply(t, removePreviewProfile(dir, owner))
}

func TestPreviewCleanupRejectsReplacementDirectory(t *testing.T) {
	base := t.TempDir()
	dir, owner := previewFixtureDirectory(t, base)
	mustApply(t, os.Rename(dir, filepath.Join(base, "original")))
	mustApply(t, os.Mkdir(dir, 0700))
	marker := filepath.Join(dir, "keep")
	mustApply(t, os.WriteFile(marker, []byte("replacement"), 0600))
	if removePreviewProfile(dir, owner) == nil {
		t.Error("removed another directory at the same path")
	}
	raw, e := os.ReadFile(marker)
	if e != nil || string(raw) != "replacement" {
		t.Fatal("changed replacement contents", e)
	}
}

func previewFixtureDirectory(t *testing.T, base string) (string, os.FileInfo) {
	t.Helper()
	dir, err := os.MkdirTemp(base, "neon-preview-")
	mustApply(t, err)
	handle, err := os.Open(dir)
	mustApply(t, err)
	info, err := handle.Stat()
	mustApply(t, err)
	mustApply(t, handle.Close())
	return dir, info
}
