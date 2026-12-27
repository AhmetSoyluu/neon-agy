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
	ctx, cancel := context.WithTimeout(lifetime, 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"--no-pager", "-c", "core.hooksPath=NUL", "-c", "core.fsmonitor=false", "-c", "user.name=Neon", "-c", "user.email=neon@localhost", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = dir
	hideConsole(cmd)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	cmd.Stdin = bytes.NewReader(input)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0")
	if index != "" {
		cmd.Env = append(cmd.Env, "GIT_INDEX_FILE="+index)
	}
	b, e := cmd.Output()
	if e != nil {
		detail := strings.TrimSpace(stderr.String())
		return nil, fmt.Errorf("git %s: %w %q", args[0], e, detail[:min(500, len(detail))])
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
	unlock, err := a.guard(checkpointGuard)
	if err != nil {
		return "", "", err
	}
	defer unlock()
	base, err := gitText(a.project, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", "", errors.New("checkpoint için en az bir Git commit'i gerekiyor")
	}
	dirty, err := gitText(a.project, "stash", "create", "Neon checkpoint")
	if err != nil {
		return "", "", err
	}
	if dirty != "" {
		base = dirty
	}
	prev, err := gitText(a.project, "for-each-ref", "--sort=-refname", "--count=1", "--format=%(refname)", checkpointPrefix)
	if err != nil {
		return "", "", err
	}
	if prev != "" {
		old, _ := gitText(a.project, "rev-parse", prev)
		if old == base {
			return strings.TrimPrefix(prev, checkpointPrefix), base, nil
		}
	}
	id := runID()
	_, err = gitText(a.project, "update-ref", checkpointPrefix+id, base, "")
	return id, base, err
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
