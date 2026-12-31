package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const checkpointPrefix = "refs/neon/checkpoints/"

var checkpointID = regexp.MustCompile("^[0-9]{8}-[0-9]{6}-[0-9a-f]{10}$")

func gitCall(dir string, input []byte, args ...string) ([]byte, error) {
	return gitIndex(dir, "", input, args...)
}
func gitIndex(dir, index string, input []byte, args ...string) ([]byte, error) {
	return gitOutput(dir, index, input, 0, args...)
}

type gitBuffer struct {
	data     bytes.Buffer
	limit    int
	overflow bool
}

func (b *gitBuffer) Write(p []byte) (int, error) {
	if b.limit > 0 && len(p) > b.limit-b.data.Len() {
		b.overflow = true
		return 0, errors.New("Git çıktı sınırı aşıldı")
	}
	return b.data.Write(p)
}

func gitOutput(dir, index string, input []byte, limit int, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(lifetime, 90*time.Second)
	defer cancel()
	b, err := gitRun(ctx, dir, index, input, limit, args...)
	if err != nil {
		return nil, err
	}
	return b, nil
}

// gitRun returns the output of a failed command as well. Some commands put
// their findings there.
func gitRun(ctx context.Context, dir, index string, input []byte, limit int, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.hooksPath=NUL", "-c", "core.fsmonitor=false", "-c", "user.name=Neon", "-c", "user.email=neon@localhost", "-c", "commit.gpgsign=false",
		// Patches are read back, so the user's own display settings must not change them.
		"-c", "diff.noprefix=false", "-c", "diff.mnemonicPrefix=false", "-c", "diff.srcPrefix=a/", "-c", "diff.dstPrefix=b/"}, args...)...)
	cmd.Dir = dir
	hideConsole(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdin = bytes.NewReader(input)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	out := gitBuffer{limit: limit}
	cmd.Stdout = &out
	e := cmd.Run()
	if out.overflow {
		return nil, errors.New("Git çıktı sınırı aşıldı")
	}
	b := out.data.Bytes()
	if e != nil {
		detail := strings.TrimSpace(stderr.String())
		return b, fmt.Errorf("git %s: %w %q", args[0], e, detail[:min(500, len(detail))])
	}
	return b, nil
}

func gitText(dir string, args ...string) (string, error) {
	b, err := gitCall(dir, nil, args...)
	return strings.TrimSpace(string(b)), err
}

func repository(dir string) string {
	root, err := gitText(dir, "rev-parse", "--show-toplevel")
	if err != nil || !filepath.IsAbs(root) {
		return ""
	}
	return canonical(root)
}

func runID() string {
	var id [5]byte
	_, _ = rand.Read(id[:])
	return time.Now().UTC().Format("20060102-150405-") + fmt.Sprintf("%x", id)
}

// git stash create does not move HEAD, change the working tree, stage
// files or push anything. An ordinary clean tree needs just its HEAD.
func (a *App) checkpoint() (string, string, error) {
	id, base, _, err := a.taskSnapshot(false)
	return id, base, err
}

// A branch starts from the committed tree only. The ordinary queue also
// snapshots tracked edits but keeps the original HEAD as a separate guard.
func (a *App) taskSnapshot(branch bool) (string, string, string, error) {
	return a.taskSnapshotAt(branch, "HEAD")
}

// A delegated branch job stays on the commit it was submitted with. New
// commits in the project do not touch its worktrees or its branch.
func (a *App) taskSnapshotAt(branch bool, commit string) (string, string, string, error) {
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", "", "", err
	}
	defer unlock()
	head, err := gitText(a.project, "rev-parse", "--verify", "--end-of-options", commit+"^{commit}")
	if err != nil {
		return "", "", "", errors.New("checkpoint için en az bir Git commit'i gerekiyor")
	}
	base := head
	if !branch {
		dirty, e := gitText(a.project, "stash", "create", "Neon checkpoint")
		if e != nil {
			return "", "", "", e
		}
		if dirty != "" {
			base = dirty
		}
	}
	prev, err := gitText(a.project, "for-each-ref", "--sort=-refname", "--count=1", "--format=%(refname)", checkpointPrefix)
	if err != nil {
		return "", "", "", err
	}
	if prev != "" {
		old, _ := gitText(a.project, "rev-parse", prev)
		if old == base {
			return strings.TrimPrefix(prev, checkpointPrefix), base, head, nil
		}
	}
	id := runID()
	_, err = gitText(a.project, "update-ref", checkpointPrefix+id, base, "")
	return id, base, head, err
}

func (a *App) checkpointCommand(args []string) error {
	if repository(a.cwd) == "" {
		return errors.New("bu klasör bir Git projesi değil")
	}
	switch {
	case len(args) == 0 || len(args) == 1 && args[0] == "al":
		id, _, err := a.checkpoint()
		if err == nil {
			fmt.Println("  Neon • Checkpoint", id)
		}
		return err
	case len(args) == 1 && args[0] == "liste":
		list, err := gitText(a.project, "for-each-ref", "--sort=-refname", "--format=%(refname:strip=3)  %(objectname:short)", checkpointPrefix)
		fmt.Println(list)
		return err
	case len(args) == 2 && args[0] == "ac" && checkpointID.MatchString(args[1]):
		target := filepath.Join(a.root, "restore", runID())
		if err := os.MkdirAll(filepath.Dir(target), 0700); err != nil {
			return err
		}
		_, err := gitText(a.project, "worktree", "add", "--detach", target, checkpointPrefix+args[1])
		if err == nil {
			fmt.Println("  Neon • Ayrı çalışma kopyası", target)
		}
		return err
	default:
		return errors.New("neon checkpoint [al|liste|ac KİMLİK]")
	}
}
