package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// A process (not just a goroutine) per terminal exercises the Windows file
// locks, owner handles, DPAPI and recovery after an ungraceful exit. The only
// shared state is an isolated test directory. All model calls are fixtures.
type handoffSignal struct {
	ID           string
	Deadline     int64
	Resume       bool
	Slot, Probes int
	Failure      string
}

func TestHandoffProcessPeer(t *testing.T) {
	key := os.Getenv("NEON_TEST_HANDOFF_PEER")
	if !conversationID.MatchString(key) {
		return
	}
	root, e := os.Getwd()
	mustApply(t, e)
	marker, e := os.ReadFile(filepath.Join(root, "fixture.key"))
	if e != nil || string(marker) != key {
		t.Fatal("invalid peer home")
	}
	in, out := json.NewDecoder(os.Stdin), json.NewEncoder(os.Stdout)
	a := App{root: root, user: filepath.Join(root, "windows"), cwd: filepath.Join(root, "proje dizini"), turnLog: io.Discard}
	a.project = a.cwd
	mustApply(t, a.load())
	mustApply(t, out.Encode(handoffSignal{}))
	for {
		var work handoffSignal
		if e := in.Decode(&work); e == io.EOF {
			return
		} else if e != nil {
			t.Fatal(e)
		}
		if !conversationID.MatchString(work.ID) || work.Deadline == 0 {
			t.Fatal("bad request")
		}
		a.cfg.Active = 1
		o := Options{Model: "gemini", Print: true, Prompt: "fixture-" + work.ID, waitQuota: true, normalPermissions: true, Args: []string{"--mode", "plan", "--sandbox"}}
		var drained [slots]bool
		step, probes := 0, 0
		if work.Resume {
			o = Options{Continue: true, selector: work.ID, waitQuota: true, Print: true}
			step = slots
			drained = [slots]bool{true, true, true}
		}
		probe := func(n int, m string) Account {
			probes++
			left := 0.8
			reset := time.UnixMilli(work.Deadline).Add(time.Duration(n-1) * time.Hour)
			if drained[n-1] && time.Now().Before(reset) {
				left = 0
			}
			return handoffReadout(n, left, reset)
		}
		run := func(n int, opt Options) Outcome {
			if step > 0 && (opt.ID != work.ID || !opt.Pending || opt.Prompt != resumeMessage || opt.Model != "gemini" || !opt.normalPermissions || !opt.bookmarkFor(work.ID, opt.Model, false, Outcome{}).Plan || !opt.bookmarkFor(work.ID, opt.Model, false, Outcome{}).Sandbox) {
				return Outcome{Err: errors.New("crossed conversations, replayed text or lost restrictions")}
			}
			if step == slots {
				if n != 1 || time.Now().UnixMilli() < work.Deadline {
					return Outcome{Err: errors.New("premature dispatch or wrong slot")}
				}
				step++
				return Outcome{ID: work.ID, Finished: true}
			}
			if n != step+1 || (step == 0 && opt.Prompt != "fixture-"+work.ID) {
				return Outcome{Err: fmt.Errorf("wrong turn %d on slot %d", step, n)}
			}
			if e := out.Encode(handoffSignal{ID: work.ID, Slot: n}); e != nil {
				return Outcome{Err: e}
			}
			var ack handoffSignal
			if e := in.Decode(&ack); e != nil || ack.ID != work.ID || ack.Slot != n {
				return Outcome{Err: errors.New("out of order")}
			}
			drained[n-1] = true
			step++
			return Outcome{ID: work.ID, Quota: true, Input: true, Progress: true}
		}
		err := a.execute(o, run, probe)
		reply := handoffSignal{ID: work.ID, Probes: probes}
		if err != nil {
			reply.Failure = err.Error()
		} else if step != slots+1 {
			reply.Failure = "missing final step"
		}
		mustApply(t, out.Encode(reply))
	}
}

type handoffPeer struct {
	cmd   *exec.Cmd
	send  *json.Encoder
	recv  *json.Decoder
	ended bool
}

func startHandoffPeer(t *testing.T, ctx context.Context, dir, key string) *handoffPeer {
	t.Helper()
	exe, e := os.Executable()
	mustApply(t, e)
	cmd := exec.CommandContext(ctx, exe, "-test.run=^TestHandoffProcessPeer$")
	hideConsole(cmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NEON_TEST_HANDOFF_PEER="+key, "GIT_CEILING_DIRECTORIES="+dir, "GORACE=atexit_sleep_ms=0")
	in, e := cmd.StdinPipe()
	mustApply(t, e)
	out, e := cmd.StdoutPipe()
	mustApply(t, e)
	mustApply(t, cmd.Start())
	peer := &handoffPeer{cmd: cmd, send: json.NewEncoder(in), recv: json.NewDecoder(out)}
	t.Cleanup(func() {
		_ = in.Close()
		if !peer.ended {
			// Only our own named fixture process, even after a failed assertion.
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	})
	peer.read(t, "", 0)
	return peer
}

func (p *handoffPeer) read(t *testing.T, id string, slot int) handoffSignal {
	t.Helper()
	var got handoffSignal
	mustApply(t, p.recv.Decode(&got))
	if got.Failure != "" || got.Slot != slot || got.ID != id {
		t.Fatalf("wanted %s/%d: %+v", id, slot, got)
	}
	return got
}

func assertHandoffPeers(t *testing.T, a *App, ids [slots]string, until int64) {
	t.Helper()
	for {
		rows, _, e := a.liveView()
		mustApply(t, e)
		ready := 0
		for _, j := range rows {
			if j.WaitUntil == until && j.Phase == "waiting" && j.Slot == 0 {
				ready++
			}
		}
		if ready == slots {
			break
		}
		if time.Now().UnixMilli() >= until {
			t.Fatalf("missing waiters %d/%d: %+v", ready, slots, rows)
		}
		time.Sleep(30 * time.Millisecond)
	}
	for _, id := range ids {
		if !conversationBusy(id) {
			t.Fatal("missing cross-process conversation lease")
		}
		b, e := a.selectBookmark(id)
		if e != nil || !b.Pending || !b.Plan || !b.Sandbox || !b.Confirm {
			t.Fatal("lost private pending bookmark", b, e)
		}
		cp, body, e := a.readBackup(id, true)
		if e != nil || cp.ID != id || string(body) != "local fixture "+id {
			t.Fatal("crossed recovery data", e)
		}
	}
}

func TestMultiProcessHandoffAndCrash(t *testing.T) {
	// Allow three real Windows children, nine Git/DPAPI checkpoints and
	// a replacement process to start on a loaded machine before reset.
	rounds, window := 1, 40*time.Second
	switch os.Getenv("NEON_TEST_COHORT") {
	case "quick":
		rounds = 3
	case "4h":
		rounds, window = 120, 2*time.Minute
	}
	a := boundTestApp(t)
	mustApply(t, os.MkdirAll(a.cwd, 0700))
	mustApply(t, a.savePrefs(Preferences{Refresh: 60, NoBalance: true, Muted: true}))
	key := randomConversation()
	mustApply(t, os.WriteFile(filepath.Join(a.root, "fixture.key"), []byte(key), 0600))
	ctx, cancel := context.WithTimeout(lifetime, time.Duration(rounds)*(window+5*time.Second)+30*time.Second)
	defer cancel()
	var peers [slots]*handoffPeer
	for i := range slots {
		peers[i] = startHandoffPeer(t, ctx, a.root, key)
	}
	var resumes int
	for iteration := 0; iteration < rounds; iteration++ {
		var ids [slots]string
		mustApply(t, a.hub(func(h *hubState) bool {
			clear(h.Empty)
			clear(h.Estimated)
			return true
		}))
		deadline := time.Now().Add(window).UnixMilli()
		for i, peer := range peers {
			ids[i] = randomConversation()
			writeDummyConversation(t, a, ids[i])
			mustApply(t, peer.send.Encode(handoffSignal{ID: ids[i], Deadline: deadline}))
		}
		for n := 1; n <= slots; n++ {
			for i, peer := range peers {
				peer.read(t, ids[i], n)
			}
			for i, peer := range peers {
				mustApply(t, peer.send.Encode(handoffSignal{ID: ids[i], Slot: n}))
			}
		}
		assertHandoffPeers(t, a, ids, deadline)
		crash := -1
		if iteration%12 == 0 {
			crash = (iteration / 12) % slots
			victim := peers[crash]
			mustApply(t, victim.cmd.Process.Kill())
			if e := victim.cmd.Wait(); e == nil {
				t.Fatal("expected abrupt stop")
			}
			victim.ended = true
			rows, _, e := a.liveView()
			if e != nil || len(rows) != slots-1 || conversationBusy(ids[crash]) {
				t.Fatalf("stale owner after abrupt stop: %v %v", rows, e)
			}
			peers[crash] = startHandoffPeer(t, ctx, a.root, key)
			mustApply(t, peers[crash].send.Encode(handoffSignal{ID: ids[crash], Deadline: deadline, Resume: true}))
			assertHandoffPeers(t, a, ids, deadline)
			resumes++
			t.Logf("cycle %d: recovered crashed worker %d from the same pending conversation", iteration+1, crash+1)
		}
		for i, peer := range peers {
			reply := peer.read(t, ids[i], 0)
			want := 7
			if i == crash {
				want = 1
			}
			if reply.Probes != want {
				t.Fatalf("worker %d had %d probes, want %d", i, reply.Probes, want)
			}
			b, e := a.selectBookmark(ids[i])
			if e != nil || b.Pending || b.ID != ids[i] || conversationBusy(ids[i]) {
				t.Fatal("wrong final bookmark or leaked lease", b, e)
			}
		}
		if rows, _, e := a.liveView(); e != nil || len(rows) != 0 {
			t.Fatal("leaked jobs", rows, e)
		}
		if len(a.recoveryList()) > keepArchives {
			t.Fatal("archive retention failed")
		}
		if iteration == 0 || (iteration+1)%10 == 0 || iteration+1 == rounds {
			t.Logf("cycles %d/%d, conversations %d, recovered peers %d; no calls to any model", iteration+1, rounds, (iteration+1)*slots, resumes)
		}
	}
}
