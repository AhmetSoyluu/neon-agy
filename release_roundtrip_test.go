package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Use the exact archive to exercise the updater with a mapped executable.
// No network access or model call is needed.
func TestLocalReleaseRoundtrip(t *testing.T) {
	if os.Getenv("NEON_TEST_RELEASE") != "package" {
		t.Skip("run after packaging")
	}
	name := "neon-" + currentVersion + "-windows-x64.zip"
	raw, e := os.ReadFile(filepath.Join("dist", name))
	mustApply(t, e)
	sums, e := os.ReadFile(filepath.Join("dist", name+".sha256"))
	mustApply(t, e)
	digest, e := parseSHA256File(sums, name)
	mustApply(t, e)
	files, e := verifiedUpdate(raw, digest)
	mustApply(t, e)
	home := t.TempDir()
	local := filepath.Join(home, "local")
	dir := filepath.Join(home, ".local", "bin")
	mustApply(t, os.MkdirAll(dir, 0700))
	mustApply(t, os.MkdirAll(filepath.Join(local, "agy", "bin"), 0700))
	mustApply(t, os.WriteFile(filepath.Join(local, "agy", "bin", "agy.exe"), []byte("stub"), 0600))
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", local)
	for n, b := range files {
		mustApply(t, os.WriteFile(filepath.Join(dir, n), b, 0600))
	}
	mustApply(t, os.WriteFile(filepath.Join(dir, updateDestinations[2]), []byte("previous"), 0600))
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	proc := exec.CommandContext(ctx, filepath.Join(dir, "neon.exe"), "mcp")
	proc.Dir = home
	hideConsole(proc)
	input, e := proc.StdinPipe()
	mustApply(t, e)
	out, e := proc.StdoutPipe()
	mustApply(t, e)
	reader := bufio.NewReader(out)
	mustApply(t, proc.Start())
	defer func() {
		input.Close()
		if proc.ProcessState == nil {
			proc.Wait()
		}
	}()
	ping := func(id int) {
		_, e := fmt.Fprintf(input, "{\"jsonrpc\":\"2.0\",\"id\":%d,\"method\":\"tools/list\"}\n", id)
		mustApply(t, e)
		line, e := reader.ReadString('\n')
		mustApply(t, e)
		if !strings.Contains(line, "neon_status") {
			t.Fatal("MCP unavailable")
		}
	}
	ping(1)
	mustApply(t, switchPayload(dir, files, func(root string) error { return checkCLI(root, currentVersion) }))
	ping(2)
	for name, data := range files {
		h, e := payloadDigest(filepath.Join(dir, name))
		mustApply(t, e)
		if h != fmt.Sprintf("%x", sha256.Sum256(data)) {
			t.Fatal("digest", name)
		}
	}
	mustApply(t, input.Close())
	mustApply(t, proc.Wait())
	cleanRetired(dir)
	entries, e := os.ReadDir(dir)
	mustApply(t, e)
	if len(entries) != len(files) {
		t.Fatal(entries)
	}
}

type updateFixture func(*http.Request) (*http.Response, error)

func (f updateFixture) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func TestUpdateHTTPBoundaries(t *testing.T) {
	old := http.DefaultTransport
	defer func() { http.DefaultTransport = old }()
	http.DefaultTransport = updateFixture(func(r *http.Request) (*http.Response, error) {
		res := &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewBufferString("abcd")), Header: make(http.Header), Request: r, ContentLength: -1}
		switch r.URL.Path {
		case "/redirect":
			res.StatusCode = 302
			res.Header.Set("Location", "https://untrusted.invalid/a")
		case "/loop":
			res.StatusCode = 302
			res.Header.Set("Location", "https://github.com/loop")
		case "/status":
			res.StatusCode = 403
		case "/large":
			res.ContentLength = 100
		case "/data":
		default:
			t.Fatal("unexpected network request")
		}
		return res, nil
	})
	for _, f := range []string{"redirect", "loop", "status", "large", "data"} {
		if _, e := updateDownload(context.Background(), "https://github.com/"+f, 3); e == nil {
			t.Fatal(f)
		}
	}
	b, e := updateDownload(context.Background(), "https://github.com/data", 4)
	if e != nil || string(b) != "abcd" {
		t.Fatal(e)
	}
}
