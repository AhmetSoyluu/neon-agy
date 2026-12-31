package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A session can stay open across several updates. Its old server would keep the
// old tools and could drop job fields that newer workers store. So the old
// process starts the installed newer program once, passes every later request to
// it and copies the replies. The client keeps its connection. The same file
// already runs for every worker, so this needs no new trust.
type handover struct {
	greeting []byte // the client's initialize line, replayed to the newer program
	watch    versionWatch
	launch   func() *exec.Cmd
	next     *successor // changed only by the read loop
	passed   atomic.Bool
	refused  string // this version did not start or ended early
}

const handoverTimeout = 10 * time.Second

func newHandover(self string) handover {
	return handover{watch: versionWatch{path: self, read: programVersion}, launch: func() *exec.Cmd {
		cmd := exec.Command(self, "mcp")
		cmd.Stderr = os.Stderr
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: windows.CREATE_NO_WINDOW}
		return cmd
	}}
}

var versionLine = regexp.MustCompile(`^Neon ([0-9]+\.[0-9]+\.[0-9]+) `)

// programVersion asks the file itself when it has no version resource. Builds
// for the command line only do not have one, and without this an update of such
// an installation stays unnoticed. The file is the one that every job starts.
func programVersion(path string) string {
	if version := installedVersion(path); version != "" || path == "" {
		return version
	}
	ctx, stop := context.WithTimeout(lifetime, 5*time.Second)
	defer stop()
	cmd := exec.CommandContext(ctx, path, "--version")
	hideConsole(cmd)
	out, err := cmd.Output()
	if m := versionLine.FindSubmatch(out); err == nil && m != nil {
		return string(m[1])
	}
	return ""
}

// versionWatch reads the version of the installed file again only after the file
// changed. The check before each request is then a single file lookup.
type versionWatch struct {
	mu      sync.Mutex
	path    string
	read    func(string) string
	version string
	size    int64
	changed time.Time
	checked time.Time
}

func (w *versionWatch) current() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	st, err := os.Stat(w.path)
	if err != nil {
		return w.version // an update moves the file for a moment
	}
	same := st.Size() == w.size && st.ModTime().Equal(w.changed)
	if same && (w.version != "" || time.Since(w.checked) < 3*time.Second) {
		return w.version
	}
	w.size, w.changed, w.checked = st.Size(), st.ModTime(), time.Now()
	w.version = w.read(w.path)
	return w.version
}

// newerInstalled is the version for the reconnect hint. After a handover there
// is nothing to reconnect.
func (h *mcpHost) newerInstalled() string {
	if h.passed.Load() {
		return ""
	}
	return h.watch.current()
}

func (h *mcpHost) successorGone() <-chan struct{} {
	if h.next == nil {
		return nil
	}
	return h.next.gone
}

func (h *mcpHost) receive(line []byte) {
	h.offerNewer()
	if h.next == nil {
		h.handle(line)
		return
	}
	m, _, _ := decodeRequest(line)
	if m.Method == "notifications/cancelled" {
		// The call may still run here, from before the handover.
		id := string(m.Params.CancelID)
		h.cancelCall(id)
		h.next.settle(id)
	}
	id := string(m.ID)
	if m.Method == "" {
		id = "" // a reply from the client expects no answer
	}
	h.next.pass(id, line)
}

func toolsChanged() object {
	return object{"jsonrpc": "2.0", "method": "notifications/tools/list_changed"}
}

func (h *mcpHost) offerNewer() {
	if h.next != nil || h.greeting == nil {
		return
	}
	version := h.watch.current()
	if !newer(version) || version == h.refused {
		return
	}
	next, err := startSuccessor(h.launch(), h.greeting, h.write)
	if err != nil {
		h.refused = version
		return
	}
	next.version = version
	h.next = next
	h.passed.Store(true)
	h.send(toolsChanged())
}

// takeBack continues in this process after the newer program ended.
func (h *mcpHost) takeBack() {
	s := h.next
	h.next, h.refused = nil, s.version
	h.passed.Store(false)
	s.in.Close()
	h.send(toolsChanged())
	h.answerLost(s, true)
}

// closeSuccessor lets the newer program finish its calls, as this one does.
func (h *mcpHost) closeSuccessor() {
	s := h.next
	if s == nil {
		return
	}
	s.in.Close()
	select {
	case <-s.gone:
	case <-h.ctx.Done():
		// Nobody reads the replies any more.
		select {
		case <-s.gone:
		case <-time.After(3 * time.Second):
			_ = s.cmd.Process.Kill()
			<-s.gone
		}
	}
	h.next = nil
	h.answerLost(s, false)
}

func (h *mcpHost) answerLost(s *successor, retry bool) {
	for _, call := range s.unanswered() {
		m, arguments, _ := decodeRequest(call.line)
		if retry && repeatable(m, arguments) {
			h.handle(call.line)
			continue
		}
		h.send(toolReply(m.ID, "Neon’un yeni sürümü yanıt vermeden kapandı. İşlem yapılmış olabilir. neon_status ile bakın, gerekirse yeniden gönderin.", true, h.newerInstalled()))
	}
}

// repeatable reports whether the same request can run twice without a second
// effect. A request_id finds the first job again. Without one, a tool that
// reaches a model would spend quota twice.
func repeatable(m rpcMessage, arguments json.RawMessage) bool {
	if m.Method != "tools/call" {
		return true
	}
	if args, err := decodeArguments(m.Params.Name, arguments); err != nil || args.RequestID != "" {
		return true
	}
	return slices.ContainsFunc(toolList(), func(tool object) bool {
		hints := tool["annotations"].(object)
		return tool["name"] == m.Params.Name && hints["idempotentHint"] == true && hints["openWorldHint"] == false
	})
}

type openCall struct {
	id   string
	line []byte
}

// successor is the newer program behind this connection.
type successor struct {
	cmd     *exec.Cmd
	in      io.WriteCloser
	version string
	gone    chan struct{} // closed after its last reply was copied
	mu      sync.Mutex
	open    []openCall
}

func startSuccessor(cmd *exec.Cmd, greeting []byte, write func(string)) (*successor, error) {
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err = cmd.Start(); err != nil {
		return nil, err
	}
	s := &successor{cmd: cmd, in: in, gone: make(chan struct{})}
	ready := make(chan bool, 1)
	go s.copyReplies(out, ready, tieToParent(cmd.Process.Pid), write)
	// A program that does not read must not block this connection.
	go func() {
		_, _ = in.Write(append(slices.Clone(greeting), "\n{\"jsonrpc\":\"2.0\",\"method\":\"notifications/initialized\"}\n"...))
	}()
	ok := false
	select {
	case ok = <-ready:
	case <-s.gone:
	case <-time.After(handoverTimeout):
	}
	if !ok {
		_ = cmd.Process.Kill()
		<-s.gone
		_ = in.Close()
		return nil, errors.New("yeni sürüm başlatılamadı")
	}
	return s, nil
}

func (s *successor) copyReplies(out io.Reader, ready chan<- bool, release func(), write func(string)) {
	defer close(s.gone)
	defer release()
	defer func() { _ = s.cmd.Wait() }()
	lines := bufio.NewReader(out)
	for greeted := false; ; {
		line, err := lines.ReadBytes('\n')
		if err != nil {
			return // an unfinished last line is not a message
		}
		var reply struct {
			ID     json.RawMessage
			Method string
			Result struct {
				ServerInfo struct{ Name, Version string }
			}
		}
		if json.Unmarshal(line, &reply) != nil {
			continue
		}
		if !greeted {
			// The client already has its own answer to initialize.
			greeted = true
			info := reply.Result.ServerInfo
			accepted := info.Name == "neon" && newer(info.Version)
			ready <- accepted
			if !accepted {
				return
			}
			continue
		}
		if reply.Method == "" {
			s.settle(string(reply.ID))
		}
		write(string(line[:len(line)-1]))
	}
}

func (s *successor) pass(id string, line []byte) {
	if id != "" {
		s.mu.Lock()
		s.open = append(s.open, openCall{id, line})
		s.mu.Unlock()
	}
	// A failed write means that the program ended. The read loop then answers
	// the open calls.
	_, _ = s.in.Write(append(slices.Clone(line), '\n'))
}

func (s *successor) settle(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if i := slices.IndexFunc(s.open, func(c openCall) bool { return c.id == id }); i >= 0 {
		s.open = slices.Delete(s.open, i, i+1)
	}
}

func (s *successor) unanswered() []openCall {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.open)
}

// tieToParent ends the child when this process ends in any way, even while the
// child is busy. Workers that the child starts leave the job object, because a
// delegated job must outlive the session.
func tieToParent(pid int) (release func()) {
	release = func() {}
	process, err := windows.OpenProcess(windows.PROCESS_SET_QUOTA|windows.PROCESS_TERMINATE, false, uint32(pid))
	if err != nil {
		return release
	}
	defer windows.CloseHandle(process)
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		return release
	}
	var limits windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
	limits.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_SILENT_BREAKAWAY_OK
	_, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&limits)), uint32(unsafe.Sizeof(limits)))
	if err != nil || windows.AssignProcessToJobObject(job, process) != nil {
		// Closed input still ends the child.
		windows.CloseHandle(job)
		return release
	}
	return func() { windows.CloseHandle(job) }
}
