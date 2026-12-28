package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const checkoutFlow = `{"steps":[
 {"action":"disabled","selector":"#pay"},
 {"action":"focus","selector":"#address"},
 {"action":"focused","selector":"#address"},
 {"action":"fill","selector":"#address","value":"Example Street"},
 {"action":"unchecked","selector":"#accept"},
 {"action":"check","selector":"#accept"},
 {"action":"check","selector":"#accept"},
 {"action":"checked","selector":"#accept"},
 {"action":"enabled","selector":"#pay"},
 {"action":"uncheck","selector":"#accept"},
 {"action":"disabled","selector":"#pay"},
 {"action":"check","selector":"#accept"},
 {"action":"click","selector":"#pay"},
 {"action":"text","selector":"#done","value":"Approved"}
]}`

func TestAutoFlowCheckout(t *testing.T) {
	a := gitFixture(t)
	mustApply(t, a.projectOptions([]string{"gorsel", "kapat"}))
	cfg := filepath.Join(a.project, pageFlowFile)
	mustApply(t, os.WriteFile(cfg, []byte(strings.Replace(checkoutFlow, "\"disabled\"", "\"disabled\",\"value\":\"true\"", 1)), 0600))
	if _, e := readPageFlow(a.project); e == nil {
		t.Fatal("invalid value")
	}
	mustApply(t, os.WriteFile(cfg, []byte(checkoutFlow), 0600))
	_, e := readPageFlow(a.project)
	mustApply(t, e)
	if browser() == "" {
		t.Skip("no local browser")
	}
	_ = gitValue(t, a.project, "add", pageFlowFile)
	_ = gitValue(t, a.project, "commit", "-qm", "flow")
	id, e := a.addTaskWithAgents("checkout", 1)
	mustApply(t, e)
	var order []string
	e = a.workQueue(id, func(w *App, role, prompt string) (string, error) {
		order = append(order, role)
		html := `<!doctype html><input id="address"><input id="accept" type="checkbox"><button id="pay" disabled>Pay</button><p id="done"></p><script>
 const checkbox=document.querySelector('#accept'), pay=document.querySelector('#pay')
 checkbox.onchange=()=>setTimeout(()=>{ pay.disabled=!checkbox.checked },60)
 pay.onclick=()=>document.querySelector('#done').innerText="Approved"
 </script>`
		switch role {
		case "swarm":
			html = strings.Replace(html, "!checkbox.checked", "innerWidth < 450 || !checkbox.checked", 1)
		case "repair":
			if !strings.Contains(prompt, "9. adım") || !strings.Contains(prompt, "enabled") || !strings.Contains(prompt, "mobil") || strings.Contains(prompt, "#pay") || strings.Contains(prompt, "Example Street") {
				return "", errors.New("bad feedback " + prompt)
			}
		case "review":
			return `{"approved":true,"report":"ok"}`, nil
		default:
			return "", errors.New("wrong role")
		}
		return "ok", os.WriteFile(filepath.Join(w.cwd, "index.html"), []byte(html+"\n"), 0600)
	}, func(string) error { return nil })
	mustApply(t, e)
	b, e := a.view()
	mustApply(t, e)
	item := b.find(id)
	if strings.Join(order, ",") != "swarm,repair,review" || item.PageTest == nil || !item.PageTest.OK || item.PageTest.Steps != 14 || strings.Join(item.Repairs, "") != "Tarayıcı" {
		t.Fatal(order, item)
	}
}
