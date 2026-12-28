package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/term"
)

// Console relays a single real keyboard to whichever local agy process owns
// the foreground turn. Its stdin reader is never duplicated during failover.
type Console struct {
	mu          sync.Mutex
	target      *os.File
	raw         *term.State
	outMode     uint32
	lastKey     time.Time
	firstSubmit int64
	eof         bool
}

func terminalSize() windows.Coord {
	w, h, err := term.GetSize(int(os.Stdout.Fd()))
	if err != nil || w < 1 || h < 1 {
		return windows.Coord{X: 110, Y: 32}
	}
	return windows.Coord{X: int16(w), Y: int16(h)}
}

// Ctrl+C goes to agy when a child is attached. During a handoff there
// may be no child, so cancel the outstanding status command and wake all
// waits without terminating other Neon terminals or changing lifetime.
func (a *App) runTerminal(o Options) error {
	ctx, stop := context.WithCancel(lifetime)
	defer stop()
	c, err := startConsole(stop)
	if err != nil {
		return err
	}
	defer c.restore()
	session := *a
	session.probeCtx = ctx
	o.interrupt = ctx.Done()
	return session.execute(o, func(n int, o Options) Outcome { return session.interactive(c, n, o) }, session.inspect)
}

func startConsole(interrupt context.CancelFunc) (*Console, error) {
	c := &Console{}
	in, out := int(os.Stdin.Fd()), windows.Handle(os.Stdout.Fd())
	if !term.IsTerminal(in) || windows.GetConsoleMode(out, &c.outMode) != nil {
		return nil, errors.New("etkileşimli mod için Windows Terminal açın veya neon -p \"isteğiniz\" kullanın")
	}
	raw, err := term.MakeRaw(in)
	if err != nil {
		return nil, err
	}
	c.raw = raw
	if err = windows.SetConsoleMode(out, c.outMode|windows.ENABLE_VIRTUAL_TERMINAL_PROCESSING); err != nil {
		_ = term.Restore(in, raw)
		return nil, err
	}
	go func() {
		buf := make([]byte, 8192)
		for {
			n, err := os.Stdin.Read(buf)
			c.mu.Lock()
			if n > 0 && c.target == nil && slices.Contains(buf[:n], byte(3)) {
				interrupt()
			}
			if n > 0 && c.target != nil {
				c.lastKey = time.Now()
				if c.firstSubmit == 0 && (slices.Contains(buf[:n], byte('\r')) || slices.Contains(buf[:n], byte('\n'))) {
					c.firstSubmit = c.lastKey.UnixNano()
				}
				_, _ = c.target.Write(buf[:n])
			}
			if err != nil {
				c.eof = true
				if c.target != nil {
					_ = c.target.Close()
				}
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
		}
	}()
	return c, nil
}

func (c *Console) restore() {
	_ = term.Restore(int(os.Stdin.Fd()), c.raw)
	fmt.Fprint(os.Stdout, "\x1b[0m\x1b[?25h")
	_ = windows.SetConsoleMode(windows.Handle(os.Stdout.Fd()), c.outMode)
}

func (c *Console) attach(f *os.File) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.target = f
	c.firstSubmit = 0
	if c.eof && f != nil {
		_ = f.Close()
	}
}

// A timestamp is sufficient for a very fast turn between two status
// samples. Never store terminal input or treat an earlier stop as new.
func (c *Console) submittedBefore(stopTime int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.firstSubmit > 0 && c.firstSubmit <= stopTime
}

func (c *Console) quiet() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return time.Since(c.lastKey) > 850*time.Millisecond
}

type terminalExit uint32

const controlExit terminalExit = 3221225786

func (code terminalExit) Error() string {
	return fmt.Sprintf("agy çıkış kodu %d", uint32(code))
}

type childTerm struct {
	console    windows.Handle
	job        windows.Handle
	input      *os.File
	process    windows.Handle
	outputDone chan struct{}
	wait       chan error
	size       windows.Coord
}

func envBlock(env []string) ([]uint16, error) {
	sorted := slices.Clone(env)
	slices.SortFunc(sorted, func(a, b string) int { return strings.Compare(strings.ToUpper(a), strings.ToUpper(b)) })
	block := make([]uint16, 0, 4096)
	for _, entry := range sorted {
		line, e := windows.UTF16FromString(entry)
		if e != nil {
			return nil, e
		}
		block = append(block, line...)
	}
	return append(block, 0), nil
}

// The child runs on its own pseudo console. An automatic Ctrl+D can never
// reach another terminal window, PowerShell, or a different user's process.
func spawnTerminal(exe string, args, env []string, cwd string, out io.Writer) (*childTerm, error) {
	path, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return nil, err
	}
	cmd, err := windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{exe}, args...)))
	if err != nil {
		return nil, err
	}
	dir, err := windows.UTF16PtrFromString(cwd)
	if err != nil {
		return nil, err
	}
	envData, err := envBlock(env)
	if err != nil {
		return nil, err
	}
	readIn, writeIn, err := os.Pipe()
	if err != nil {
		return nil, err
	}
	defer readIn.Close()
	readOut, writeOut, err := os.Pipe()
	if err != nil {
		writeIn.Close()
		return nil, err
	}
	defer writeOut.Close()
	child := &childTerm{size: terminalSize(), input: writeIn, outputDone: make(chan struct{}), wait: make(chan error, 1)}
	ok := false
	defer func() {
		if !ok {
			writeIn.Close()
			readOut.Close()
			if child.console != 0 {
				windows.ClosePseudoConsole(child.console)
			}
		}
	}()
	if err = windows.CreatePseudoConsole(child.size, windows.Handle(readIn.Fd()), windows.Handle(writeOut.Fd()), 0, &child.console); err != nil {
		return nil, fmt.Errorf("Windows sanal terminal açılamadı: %w", err)
	}
	attr, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, err
	}
	defer attr.Delete()
	// The Win32 attribute takes an HPCON value, not an address to the value.
	hp := *(*unsafe.Pointer)(unsafe.Pointer(&child.console))
	if err = attr.Update(windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE, hp, unsafe.Sizeof(child.console)); err != nil {
		return nil, err
	}
	si := windows.StartupInfoEx{ProcThreadAttributeList: attr.List()}
	// Inherited redirected handles would otherwise bypass the pseudo console.
	si.Flags = windows.STARTF_USESTDHANDLES
	si.Cb = uint32(unsafe.Sizeof(si))
	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT)
	err = windows.CreateProcess(path, cmd, nil, nil, false, flags, &envData[0], dir, &si.StartupInfo, &pi)
	runtime.KeepAlive(attr)
	if err != nil {
		return nil, err
	}
	windows.CloseHandle(pi.Thread)
	child.process = pi.Process
	ok = true
	go func() {
		_, _ = io.Copy(out, readOut)
		readOut.Close()
		close(child.outputDone)
	}()
	go func() {
		_, err := windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		var code uint32
		if err == nil {
			err = windows.GetExitCodeProcess(pi.Process, &code)
		}
		if err == nil && code != 0 {
			err = terminalExit(code)
		}
		child.wait <- err
	}()
	return child, nil
}

func (p *childTerm) resize() {
	if s := terminalSize(); s != p.size {
		if windows.ResizePseudoConsole(p.console, s) == nil {
			p.size = s
		}
	}
}

func (p *childTerm) close() {
	_ = p.input.Close()
	windows.ClosePseudoConsole(p.console)
	windows.CloseHandle(p.process)
	if p.job != 0 {
		windows.CloseHandle(p.job)
	}
	<-p.outputDone
}
