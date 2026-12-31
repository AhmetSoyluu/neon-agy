package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// TestMCPNewerProgram is the newer program of the tests below. It runs in its
// own process and does nothing in a normal test run.
func TestMCPNewerProgram(t *testing.T) {
	mode := os.Getenv("NEON_TEST_MCP_CHILD")
	if mode == "" {
		return
	}
	defer os.Exit(0)
	log, err := os.OpenFile(os.Getenv("NEON_TEST_MCP_LOG"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		os.Exit(9)
	}
	fmt.Fprintf(log, "start %d\n", os.Getpid())
	if mode == "silent" {
		os.Exit(3)
	}
	version := "99.0.0"
	if mode == "older" {
		version = "0.1.0"
	}
	lines := bufio.NewScanner(os.Stdin)
	for lines.Scan() {
		fmt.Fprintln(log, lines.Text())
		m, _, _ := decodeRequest(lines.Bytes())
		answer := func(result string) {
			fmt.Printf("{\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":%s}\n", m.ID, result)
		}
		switch {
		case m.Method == "initialize":
			answer(`{"serverInfo":{"name":"neon","version":"` + version + `"}}`)
			if mode == "stubborn" {
				worker := exec.Command(os.Args[0], "-test.run=^TestExitWorkerFixture$")
				worker.Env = append(os.Environ(), "NEON_TEST_WAIT_CHILD=1")
				hideConsole(worker)
				if worker.Start() == nil {
					fmt.Fprintf(log, "worker %d\n", worker.Process.Pid)
				}
				time.Sleep(time.Minute) // reads no more input and misses its end
			}
		case m.Params.Name == "neon_queue" && mode == "dies":
			os.Exit(4)
		case m.Params.Name == "neon_status" && mode == "dies":
		case m.Params.Name != "":
			fmt.Println("not a protocol line")
			answer(`{"content":[{"type":"text","text":"yeni ` + m.Params.Name + `"}],"isError":false}`)
		case m.Method == "tools/list":
			answer(`{"tools":[{"name":"neon_next"}]}`)
		}
	}
}

type mcpClient struct {
	t       *testing.T
	host    *mcpHost
	in      io.WriteCloser
	replies chan string
	done    chan error
	exe     string
	log     string
}

func newerProgram(mode, log string) func() *exec.Cmd {
	return func() *exec.Cmd {
		cmd := exec.Command(os.Args[0], "-test.run=^TestMCPNewerProgram$")
		cmd.Env = append(os.Environ(), "NEON_TEST_MCP_CHILD="+mode, "NEON_TEST_MCP_LOG="+log)
		hideConsole(cmd)
		return cmd
	}
}

// The fake installed file holds its version as text.
func fakeInstall(t *testing.T, path, version string) {
	t.Helper()
	mustApply(t, os.WriteFile(path, []byte(version+strings.Repeat(" ", len(version))), 0600))
}

func fakeInstalled(path string) string {
	raw, _ := os.ReadFile(path)
	return strings.TrimSpace(string(raw))
}

func connectMCP(t *testing.T, a *App, mode string) *mcpClient {
	t.Helper()
	dir := t.TempDir()
	c := &mcpClient{t: t, replies: make(chan string, 64), done: make(chan error, 1), exe: filepath.Join(dir, "neon.exe"), log: filepath.Join(dir, "log")}
	fakeInstall(t, c.exe, currentVersion)
	a.self = c.exe
	r, w := io.Pipe()
	out, dst := io.Pipe()
	h := newMCPHost(a, dst)
	h.watch.read = fakeInstalled
	h.launch = newerProgram(mode, c.log)
	c.host, c.in = h, w
	go func() { c.done <- h.serve(r); dst.Close() }()
	go func() {
		defer close(c.replies)
		for lines := bufio.NewReader(out); ; {
			line, err := lines.ReadString('\n')
			if err != nil {
				return
			}
			c.replies <- line
		}
	}()
	t.Cleanup(func() { w.Close(); out.Close() })
	return c
}

func (c *mcpClient) send(lines ...string) {
	c.t.Helper()
	_, err := io.WriteString(c.in, strings.Join(lines, "\n")+"\n")
	mustApply(c.t, err)
}

func (c *mcpClient) next() (rpcReply, string) {
	c.t.Helper()
	select {
	case line, ok := <-c.replies:
		var r rpcReply
		if !ok || json.Unmarshal([]byte(line), &r) != nil {
			c.t.Fatal("no valid reply", line)
		}
		return r, line
	case <-time.After(20 * time.Second):
		c.t.Fatal("no reply")
	}
	return rpcReply{}, ""
}

func (c *mcpClient) expect(id, want string) {
	c.t.Helper()
	if r, line := c.next(); string(r.ID) != id || !strings.Contains(line, want) {
		c.t.Fatalf("wanted %s with %q, got %s", id, want, line)
	}
}

func (c *mcpClient) expectToolsChanged() {
	c.t.Helper()
	if r, line := c.next(); r.Method != "notifications/tools/list_changed" || len(r.ID) != 0 {
		c.t.Fatal(line)
	}
}

func (c *mcpClient) close() {
	c.t.Helper()
	c.in.Close()
	select {
	case err := <-c.done:
		mustApply(c.t, err)
	case <-time.After(20 * time.Second):
		c.t.Fatal("server did not end")
	}
}

// waitRunning waits until so many calls run in the old process.
func (c *mcpClient) waitRunning(want int) {
	c.t.Helper()
	for range 400 {
		c.host.mu.Lock()
		n := len(c.host.active)
		c.host.mu.Unlock()
		if n == want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	c.t.Fatal("calls did not start")
}

func (c *mcpClient) starts() (n int, log string) {
	raw, _ := os.ReadFile(c.log)
	return strings.Count(string(raw), "start "), string(raw)
}

const (
	helloLine = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","clientInfo":{"name":"test"}}}`
	readyLine = `{"jsonrpc":"2.0","method":"notifications/initialized"}`
)

func listLine(id int) string {
	return fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/list"}`, id)
}

func TestMCPHandsOverToTheInstalledNewerVersion(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	job := submitTest(t, a, toolArgs{Mode: "consult", Task: "test", RequestID: "handover-001"})
	root, _ := json.Marshal(a.project)
	c := connectMCP(t, a, "ok")
	c.send(helloLine, readyLine)
	c.expect("1", `"version":"`+currentVersion+`"`)
	c.send(listLine(2))
	c.expect("2", "neon_status")
	// Two calls that are still running when the update arrives.
	c.send(toolLine(3, "neon_wait", `{"project":`+string(root)+`,"id":"`+job+`","seconds":8}`), toolLine(4, "neon_wait", `{"project":`+string(root)+`,"id":"`+job+`","seconds":170}`))
	c.waitRunning(2)
	fakeInstall(t, c.exe, "99.0.0")
	c.send(listLine(5))
	c.expectToolsChanged()
	c.expect("5", "neon_next")
	c.send(toolLine(6, "neon_brand_new", `{"any":1}`))
	c.expect("6", "yeni neon_brand_new")
	c.send(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":4}}`)
	// The old process answers its own call, without a hint to reconnect.
	r, line := c.next()
	if string(r.ID) != "3" || !strings.Contains(r.text(), job) || len(r.Result.Content) != 1 {
		t.Fatal(line)
	}
	c.send(listLine(7))
	c.expect("7", "neon_next")
	c.close()
	n, log := c.starts()
	if n != 1 || !strings.Contains(log, helloLine) || !strings.Contains(log, readyLine) || !strings.Contains(log, `"requestId":4`) || strings.Contains(log, `"id":3`) {
		t.Fatal(n, log)
	}
	if _, more := <-c.replies; more {
		t.Fatal("answered a cancelled call")
	}
}

func TestMCPStaysWhenTheNewVersionFails(t *testing.T) {
	for _, mode := range []string{"silent", "older"} {
		t.Run(mode, func(t *testing.T) {
			a := gitFixture(t)
			c := connectMCP(t, a, mode)
			c.send(helloLine)
			c.expect("1", currentVersion)
			fakeInstall(t, c.exe, "99.0.0")
			for id := 2; id < 5; id++ {
				c.send(listLine(id))
				c.expect(strconv.Itoa(id), "neon_status")
			}
			c.send(toolLine(5, "neon_projects", `{}`))
			if r, line := c.next(); len(r.Result.Content) != 2 || !strings.Contains(r.Result.Content[1].Text, "99.0.0") {
				t.Fatal("no reconnect hint", line)
			}
			if n, _ := c.starts(); n != 1 {
				t.Fatal("same version tried again", n)
			}
			// A later update gets its own try.
			fakeInstall(t, c.exe, "100.0.0")
			c.send(listLine(6))
			c.expect("6", "neon_status")
			if n, _ := c.starts(); n != 2 {
				t.Fatal("next version not tried", n)
			}
			c.close()
		})
	}
}

func TestMCPIgnoresOlderAndUnreadableFiles(t *testing.T) {
	a := gitFixture(t)
	c := connectMCP(t, a, "ok")
	c.send(helloLine)
	c.expect("1", currentVersion)
	for i, version := range []string{"0.1.0", currentVersion, "", "broken"} {
		fakeInstall(t, c.exe, version)
		c.send(listLine(i + 2))
		c.expect(strconv.Itoa(i+2), "neon_status")
	}
	mustApply(t, os.Remove(c.exe))
	c.send(listLine(9))
	c.expect("9", "neon_status")
	c.close()
	if n, _ := c.starts(); n != 0 {
		t.Fatal("started an older version")
	}
}

func TestMCPContinuesAfterTheNewVersionEnds(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	root, _ := json.Marshal(a.project)
	c := connectMCP(t, a, "dies")
	c.send(helloLine)
	c.expect("1", currentVersion)
	fakeInstall(t, c.exe, "99.0.0")
	c.send(listLine(2))
	c.expectToolsChanged()
	c.expect("2", "neon_next")
	// Neither gets an answer before the program ends. Only the read is repeated.
	// A reply from the client is not a request that waits for one.
	c.send(`{"jsonrpc":"2.0","id":77,"result":{}}`, toolLine(3, "neon_status", `{"project":`+string(root)+`}`), toolLine(4, "neon_queue", `{"project":`+string(root)+`,"task":"x"}`))
	c.expectToolsChanged()
	got := map[string]rpcReply{}
	for range 2 {
		r, _ := c.next()
		got[string(r.ID)] = r
	}
	if r := got["3"]; r.Result.IsError || r.text() == "" {
		t.Fatal(got)
	}
	if r := got["4"]; !r.Result.IsError || !strings.Contains(r.text(), "neon_status") {
		t.Fatal(got)
	}
	b, err := a.view()
	mustApply(t, err)
	if len(b.Tasks) != 0 {
		t.Fatal("repeated a call with an effect")
	}
	c.send(listLine(5))
	c.expect("5", "neon_status")
	c.close()
	if n, _ := c.starts(); n != 1 {
		t.Fatal("started the failed version again")
	}
}

// A lost call must not spend quota or start a job a second time.
func TestOnlyHarmlessCallsAreRepeated(t *testing.T) {
	for _, tc := range []struct {
		tool, arguments string
		want            bool
	}{
		{"neon_wait", `{"id":"a","seconds":60}`, true},
		{"neon_task_diff", `{"id":"a"}`, true},
		{"neon_delegate", `{"task":"a","request_id":"again-0001"}`, true},
		{"neon_research", `{"question":"a","request_id":"again-0001"}`, true},
		{"neon_review", `{"base":"HEAD","request_id":"again-0001"}`, true},
		{"neon_review", `{"goal":"a"}`, false},
		{"neon_review", `{"background":true}`, false},
		{"neon_queue", `{"task":"a"}`, false},
		{"neon_memory", `{"action":"add","text":"a"}`, false},
		{"neon_frame", `{"seconds":1}`, false},
		// The error comes again, nothing else.
		{"neon_delegate", `{"task":"a","allowed_path":"src"}`, true},
	} {
		m, arguments, problem := decodeRequest([]byte(toolLine(1, tc.tool, tc.arguments)))
		if problem != nil || repeatable(m, arguments) != tc.want {
			t.Errorf("%s %s", tc.tool, tc.arguments)
		}
	}
}

// TestMCPOldProgram is the session process that the next test kills.
func TestMCPOldProgram(t *testing.T) {
	exe := os.Getenv("NEON_TEST_MCP_PARENT")
	if exe == "" {
		return
	}
	h := newMCPHost(&App{self: exe}, os.Stdout)
	h.watch.read = fakeInstalled
	h.launch = newerProgram("stubborn", exe+".log")
	_ = h.serve(os.Stdin)
	os.Exit(0)
}

func TestMCPNewVersionEndsWithItsSession(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "neon.exe")
	fakeInstall(t, exe, "99.0.0")
	session := exec.Command(os.Args[0], "-test.run=^TestMCPOldProgram$")
	session.Env = append(os.Environ(), "NEON_TEST_MCP_PARENT="+exe)
	hideConsole(session)
	in, err := session.StdinPipe()
	mustApply(t, err)
	out, err := session.StdoutPipe()
	mustApply(t, err)
	mustApply(t, session.Start())
	defer func() { _ = session.Process.Kill(); _ = session.Wait() }()
	_, err = io.WriteString(in, helloLine+"\n"+readyLine+"\n")
	mustApply(t, err)
	lines := bufio.NewReader(out)
	for want := range []string{"hello", "changed"} {
		line, e := lines.ReadString('\n')
		if e != nil || want == 1 && !strings.Contains(line, "list_changed") {
			t.Fatal(line, e)
		}
	}
	pid := func(label string) windows.Handle {
		t.Helper()
		for range 100 {
			raw, _ := os.ReadFile(exe + ".log")
			for line := range strings.Lines(string(raw)) {
				if rest, ok := strings.CutPrefix(line, label+" "); ok && strings.HasSuffix(line, "\n") {
					n, e := strconv.Atoi(strings.TrimSpace(rest))
					mustApply(t, e)
					h, e := windows.OpenProcess(windows.SYNCHRONIZE|windows.PROCESS_TERMINATE, false, uint32(n))
					mustApply(t, e)
					return h
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("missing process", label)
		return 0
	}
	child, worker := pid("start"), pid("worker")
	defer windows.CloseHandle(child)
	defer windows.CloseHandle(worker)
	defer windows.TerminateProcess(worker, 0)
	mustApply(t, session.Process.Kill())
	if state, e := windows.WaitForSingleObject(child, 5000); e != nil || state != windows.WAIT_OBJECT_0 {
		t.Fatal("the newer program outlived its session", state, e)
	}
	// Delegated work goes on after a session ends.
	if state, e := windows.WaitForSingleObject(worker, 300); e != nil || state == windows.WAIT_OBJECT_0 {
		t.Fatal("a worker ended with the session", state, e)
	}
}

func TestVersionIsReadOnlyAfterTheFileChanged(t *testing.T) {
	path := filepath.Join(t.TempDir(), "neon.exe")
	reads := 0
	w := versionWatch{path: path, read: func(p string) string { reads++; return fakeInstalled(p) }}
	if w.current() != "" || reads != 0 {
		t.Fatal("read a missing file")
	}
	fakeInstall(t, path, "6.4.0")
	for range 5 {
		if w.current() != "6.4.0" {
			t.Fatal("wrong version")
		}
	}
	fakeInstall(t, path, "6.10.0")
	for range 5 {
		if w.current() != "6.10.0" {
			t.Fatal("missed the update")
		}
	}
	mustApply(t, os.Remove(path))
	if w.current() != "6.10.0" || reads != 2 {
		t.Fatal(reads)
	}
}

// Installations without a version resource must notice an update too.
func TestVersionOfAProgramWithoutResource(t *testing.T) {
	broken := filepath.Join(t.TempDir(), "broken.exe")
	fakeInstall(t, broken, "99.0.0")
	if programVersion("") != "" || programVersion(broken+".missing") != "" || programVersion(broken) != "" {
		t.Fatal("version of an unusable file")
	}
	exe := filepath.Join(t.TempDir(), "neon.exe")
	olderProgram(t, exe, "0.0.1")
	if installedVersion(exe) != "" || programVersion(exe) != "0.0.1" {
		t.Fatal("wrong version", programVersion(exe))
	}
}
