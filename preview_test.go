package main

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestActualResponsiveCapture(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	dir, out := t.TempDir(), t.TempDir()
	mustApply(t, os.WriteFile(filepath.Join(dir, "index.html"), []byte(`<!doctype html><style>body{background:blue}@media(max-width:400px){body{background:red}}</style>`), 0600))
	mustApply(t, capturePages(dir, out))
	for _, screen := range []string{"mobil", "masaustu"} {
		f, e := os.Open(filepath.Join(out, screen+".png"))
		mustApply(t, e)
		img, e := png.Decode(f)
		f.Close()
		mustApply(t, e)
		r, _, b, _ := img.At(100, 100).RGBA()
		if screen == "mobil" && r != 65535 || screen == "masaustu" && b != 65535 {
			t.Fatal(screen, r, b)
		}
	}
}
