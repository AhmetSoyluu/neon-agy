package main

import (
	"encoding/json"
	"io"
	"testing"
	"time"
)

func TestConcurrentMCPWaitCancellationLeavesJob(t *testing.T) {
	a := gitFixture(t)
	a.project = a.cwd
	allowDelegate(t, a)
	id := submitTest(t, a, toolArgs{Mode: "consult", Task: "test", RequestID: "parallel-001"})
	r, w := io.Pipe()
	out, writer := io.Pipe()
	done := make(chan error, 1)
	go func() { done <- a.serveMCP(r, writer); writer.Close() }()
	defer w.Close()
	defer out.Close()
	replies := make(chan object, 8)
	go func() {
		dec := json.NewDecoder(out)
		for {
			var msg object
			if dec.Decode(&msg) != nil {
				return
			}
			replies <- msg
		}
	}()
	enc := json.NewEncoder(w)
	send := func(num int, name string) {
		mustApply(t, enc.Encode(object{"jsonrpc": "2.0", "method": "tools/call", "id": num, "params": object{"name": name, "arguments": object{"project": a.project, "seconds": 20, "id": id}}}))
	}
	send(1, "neon_wait")
	time.Sleep(80 * time.Millisecond)
	started := time.Now()
	go func() {
		json.NewEncoder(w).Encode(object{"jsonrpc": "2.0", "method": "tools/call", "id": 2, "params": object{"name": "neon_projects"}})
	}()
	select {
	case reply := <-replies:
		if reply["id"] != float64(2) || reply["result"].(object)["isError"] != false {
			t.Fatal(reply)
		}
		t.Log("neon_projects latency", time.Since(started))
	case <-time.After(time.Second):
		t.Fatal("blocked by neon_wait")
	}
	mustApply(t, enc.Encode(object{"jsonrpc": "2.0", "method": "notifications/cancelled", "params": object{"requestId": 1}}))
	w.Close()
	select {
	case err := <-done:
		mustApply(t, err)
	case <-time.After(time.Second):
		t.Fatal("wait not cancelled")
	}
	b, err := a.view()
	mustApply(t, err)
	if b.find(id).Delegate.Cancel || delegationFinished(b.find(id)) {
		t.Fatal("cancelled job")
	}
}
