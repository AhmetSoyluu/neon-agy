package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestUpdateDeliveryRollsBack(t *testing.T) {
	for _, fail := range []string{"", "before", "after", "missing"} {
		t.Run("mode-"+fail, func(t *testing.T) {
			dir := t.TempDir()
			payload := map[string][]byte{}
			for i, name := range updateDestinations {
				if fail != "missing" || i != 1 {
					mustApply(t, os.WriteFile(filepath.Join(dir, name), []byte("old-"+name), 0600))
				}
				payload[name] = []byte("new-" + name)
			}
			err := switchPayload(dir, payload, func(path string) error {
				if fail == "before" && !sameLocalPath(dir, path) || fail == "after" && sameLocalPath(dir, path) {
					return errors.New("simulated health failure")
				}
				return nil
			})
			if (err == nil) != (fail == "") {
				t.Fatal(err)
			}
			for i, name := range updateDestinations {
				got, e := os.ReadFile(filepath.Join(dir, name))
				if fail == "missing" && i == 1 {
					if e == nil {
						t.Fatal("unowned install")
					}
					continue
				}
				if fail == "" && string(got) != "new-"+name || fail != "" && string(got) != "old-"+name {
					t.Fatalf("%q : %v", got, e)
				}
			}
			entries, e := os.ReadDir(dir)
			mustApply(t, e)
			for _, item := range entries {
				if strings.HasPrefix(item.Name(), ".neon-") {
					t.Fatal(item.Name())
				}
			}
		})
	}
}
func TestUpdateTrustAndArchiveBoundaries(t *testing.T) {
	for _, url := range []string{"http://github.com/test", "https://any.example.invalid/path", "https://github.com.evil.invalid/x", "https://x@github.com/a", "https://github.com:99/foo"} {
		if allowedUpdateURL(url) {
			t.Fatal(url)
		}
	}
	if !allowedUpdateURL("https://release-assets.githubusercontent.com/asset") {
		t.Fatal("bad allowlist")
	}
	for _, extra := range []string{"../file", "bad", "neon.exe", ""} {
		var b bytes.Buffer
		w := zip.NewWriter(&b)
		for _, n := range []string{"neon.exe", "README.md", "THIRD_PARTY_NOTICES.txt", "Neon Panel.exe", extra} {
			if n == "" {
				n = "install.ps1"
			}
			f, e := w.Create(n)
			mustApply(t, e)
			_, e = f.Write([]byte("not a Windows build"))
			mustApply(t, e)
		}
		mustApply(t, w.Close())
		for _, hash := range []string{strings.Repeat("a", 64), fmt.Sprintf("%x", sha256.Sum256(b.Bytes()))} {
			if _, e := verifiedUpdate(b.Bytes(), hash); e == nil {
				t.Fatalf("unsafe archive %s", extra)
			}
		}
	}
}
func TestUpdateMappedPredecessor(t *testing.T) {
	dir := t.TempDir()
	payload := map[string][]byte{}
	for _, n := range updateDestinations {
		mustApply(t, os.WriteFile(filepath.Join(dir, n), []byte("old"), 0600))
		payload[n] = []byte("new")
	}
	f, e := os.Open(filepath.Join(dir, updateDestinations[1]))
	mustApply(t, e)
	defer f.Close()
	if switchPayload(dir, payload, func(string) error { return nil }) == nil {
		t.Fatal("locked target should fail")
	}
	for _, n := range updateDestinations {
		b, _ := os.ReadFile(filepath.Join(dir, n))
		if string(b) != "old" {
			t.Fatal(n)
		}
	}
}
