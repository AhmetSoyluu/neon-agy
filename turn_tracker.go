package main

// Read only official state and stop events. Do not infer task completion
// from a quiet terminal, an approval pause, or the user closing a shell.
type turnTracker struct {
	approval bool
	lastStop int64
	active   bool
	fallback bool
}

func (t *turnTracker) observe(a *App, e Event, s Stop, hasStop bool) {
	phase := "opening"
	switch e.State {
	case "reviewing", "waiting_for_approval", "awaiting_approval":
		phase = "review"
	case "tool_use":
		phase = "tool"
	case "working":
		phase = "working"
	case "idle":
		phase = "idle"
	case "authenticating":
		phase = "auth"
	case "error":
		phase = "error"
	default:
		if e.State != "" {
			phase = "running"
		}
	}
	if e.busy() && phase == "idle" {
		phase = "working"
	}
	if (e.State == "waiting_for_approval" || e.State == "awaiting_approval") && !t.approval {
		a.alert("review", 0)
	}
	t.approval = e.State == "waiting_for_approval" || e.State == "awaiting_approval"
	a.progress(phase, e.Model.ID)
	if phase == "working" || phase == "tool" {
		t.active = true
		t.fallback = false
	}
	if hasStop && s.When != 0 && s.When != t.lastStop && s.Idle && !e.busy() && (e.ID == "" || s.ID == e.ID) {
		if !s.Error && !s.Canceled && phase != "idle" {
			return
		}
		t.lastStop = s.When
		t.active = false
		switch {
		case s.Canceled || s.Quota || s.Ambiguous || s.Transient:
		case s.Error:
			a.alert("error", 0)
		case phase == "idle" && !t.fallback:
			a.alert("done", 0)
		}
	} else if !hasStop && t.active && phase == "idle" {
		t.active = false
		t.fallback = true
		a.alert("done", 0)
	}
}
