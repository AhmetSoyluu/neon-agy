package main

import (
	"strings"
	"testing"
)

// A value set underneath a modal, a click on a descendant of a disabled
// button and transparent status text must not count as successful UI steps.
func TestLocalFlowRejectsFalseSuccesses(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := flowExample(t, `<!doctype html><meta charset=utf-8>
<style>
input{display:block;width:140px;height:30px}
@media(min-width:1000px){.cover{position:fixed;z-index:20;inset:0 0 auto 0;height:70px;background:#bbb}}
@media(max-width:500px){#reply{opacity:0}}
</style>
<input id="search">
<button type=button><span id="action">Search</span></button>
<output id="status">State <span id="reply">done</span></output>
<div class="cover"></div>
<script>if(innerWidth>500 && innerWidth<1000) document.querySelector('button').disabled=true;</script>`,
		`{"steps":[{"action":"fill","selector":"#search","value":"demo"},{"action":"click","selector":"#action"},{"action":"text","selector":"#status","value":"done"}]}`)
	report, err := runFlowCommand(t, a, "--json")
	if err == nil || report.OK || len(report.Screens) != 3 {
		t.Fatalf("unusable controls passed the check: %+v, %v", report, err)
	}
	want := []string{"tıklanamıyor", "düzenlenemez", "metin"}
	for i, r := range report.Screens {
		if r.OK || r.Completed != i || r.FailedStep != i+1 || !strings.Contains(r.Reason, want[i]) {
			t.Errorf("incorrect reason for %s: %+v", r.Name, r)
		}
	}
}

func TestLocalFlowHandlesLateContentAndTransparentPlaceholder(t *testing.T) {
	if browser() == "" {
		t.Skip("Windows browser missing")
	}
	a := flowExample(t, `<!doctype html><meta charset="utf-8">
<div style="opacity:0">Invisible placeholder</div>
<script>
if (innerWidth>500) setTimeout(()=>{
const title=document.createElement('h2');title.textContent='Loaded';document.body.appendChild(title);
},430);
</script>`, "")
	report, e := runFlowCommand(t, a, "--json")
	if e == nil || report.OK || len(report.Screens) != 3 {
		t.Fatalf("unexpected report %+v %v", report, e)
	}
	for _, r := range report.Screens {
		if r.Name == "mobil" && (r.OK || !strings.Contains(r.Reason, "içerik")) {
			t.Error("transparent text is not a rendered page", r)
		}
		if r.Name != "mobil" && !r.OK {
			t.Error("page failed before dynamic content loaded", r)
		}
	}
}
