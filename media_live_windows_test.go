package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Explicit opt-in only. Generate a small local clip with no user content.
// Real profile queries and real media reads. Quota errors are simulated
// after a successful read. Test selections/activity are stored in t.TempDir.
func TestLiveMediaRelay(t *testing.T) {
	if os.Getenv("NEON_LIVE_MEDIA") != "1" {
		t.Skip("requires three signed-in profiles and consumes Gemini quota")
	}
	a, err := openApp()
	if err != nil {
		t.Fatal(err)
	}
	unlock, err := a.lock()
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if err := a.load(); err != nil {
		t.Fatal(err)
	}
	if a.cfg.Manual {
		t.Fatal("test requires automatic switching")
	}
	ff := filepath.Join(a.root, "tools", "ffmpeg", "bin", "ffmpeg.exe")
	if _, err = os.Stat(ff); err != nil {
		ff, err = exec.LookPath("ffmpeg.exe")
		if err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "girdi.mp4")
	cmd := exec.Command(ff, "-nostdin", "-v", "error",
		"-f", "lavfi", "-i", "color=c=blue:s=480x270:d=2:r=8",
		"-f", "lavfi", "-i", "color=c=red:s=480x270:d=2:r=8",
		"-f", "lavfi", "-i", "sine=frequency=800:duration=1.4",
		"-filter_complex", "[0:v][1:v]concat=n=2:v=1:a=0[v];[2:a]apad=whole_dur=4[a]",
		"-map", "[v]", "-map", "[a]", "-c:v", "libx264", "-pix_fmt", "yuv420p", "-c:a", "aac", out)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	req := mediaRequest{File: out, Model: "gemini-4-neon-high", Seconds: 100,
		Prompt: "Open the file girdi.mp4 in the current folder with your file reading tool and perceive it directly. Watch and listen. Do not use any other tool or open any other files. Reply in English, with just the two screen colors in order and the color during the tone."}
	dir, err := req.stage()
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	router := testApp(t)
	var calls []int
	rep, err := router.mediaPool(req.Model, a.inspect, func(n int) (mediaReply, Outcome) {
		calls = append(calls, n)
		r, res := a.analyzeMedia(n, dir, req)
		if res.Err != nil || !res.Finished || !r.Read || res.Quota {
			t.Fatalf("profile %d did not complete the media turn: %v", n, res.Err)
		}
		str := strings.ToLower(r.Response)
		first, second := strings.Index(str, "blue"), strings.Index(str, "red")
		if first < 0 || second <= first {
			t.Fatalf("profile %d did not identify the colors", n)
		}
		t.Logf("slot %d verified synthetic clip. Colors in order: yes. Audio answer: %t. Conversation: %s", n, strings.Count(str, "blue") > 1, res.ID)
		if n < 3 {
			return r, a.classifyResult(n, req.Model, Outcome{Message: "Model quota exhausted"}, nil)
		}
		return r, res
	})
	if err != nil || !slices.Equal(calls, []int{1, 2, 3}) || !rep.Read || rep.Slot != 3 {
		t.Fatal(calls, err)
	}
}
