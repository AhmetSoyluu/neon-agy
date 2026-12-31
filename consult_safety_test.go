package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConsultMCPTaskText(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	safe := "Bu metnin anahtar kelimesi depodur. Token, şifre ve parola hakkında yaz. https://example.org/docs/1234567890/guide?lang=tr"
	id := submitTest(t, a, toolArgs{Task: safe, Mode: "consult", RequestID: "accept.safe", MaxCalls: 1})
	mustApply(t, a.runDelegation(id, func(*App, string, string) (string, error) { return safe, nil }, nil))
	raw, err := a.waitDelegation(id, 0)
	mustApply(t, err)
	var out struct {
		Success         bool
		Summary, Report string
	}
	mustApply(t, json.Unmarshal([]byte(raw), &out))
	if !out.Success || out.Report != safe || out.Summary != safe {
		t.Fatal("safe report or summary suppressed")
	}
	if !hasSecret(safe) {
		t.Fatal("memory policy changed")
	}
}

func TestConsultMCPReportRules(t *testing.T) {
	a := gitFixture(t)
	allowDelegate(t, a)
	tests := []struct{ rule, report string }{
		{"report_size", strings.Repeat("x", (2<<20)+1)},
		{"credential_assignment", "anahtar=abc000"},
		{"credential_assignment", "parola: \"abc000\""},
		{"credential_assignment", "şifre = abc000"},
		{"credential_assignment", "https://example.org/p?x=1&access_token=abc000"},
		{"credential_assignment", `{"token":"abc000"}`},
		{"provider_key", "sk-" + strings.Repeat("abc000", 5)},
		{"provider_key", "ghp_" + strings.Repeat("abc000", 5)},
		{"provider_key", "AIza" + strings.Repeat("abc000", 5)},
		{"pem_block", "-----BEGIN RSA PRIVATE KEY-----\nabc000"},
		{"bearer", "Bearer abc000abc000"},
		{"url_credentials", "https://demo:abc000@example.org/docs"},
	}
	for i, tc := range tests {
		if i != 0 {
			_, e := a.acceptDelegation(toolArgs{Mode: "consult", Task: tc.report, RequestID: fmt.Sprintf("block.t.%d", i)}, func(string) error { t.Fatal("unsafe model dispatch"); return nil })
			if e == nil || !strings.Contains(e.Error(), tc.rule) || strings.Contains(e.Error(), "abc000") {
				t.Errorf("task case %d should return rule %s", i, tc.rule)
			}
		}
		id := submitTest(t, a, toolArgs{Task: "check", Mode: "consult", RequestID: fmt.Sprintf("block.r.%d", i)})
		e := a.runDelegation(id, func(*App, string, string) (string, error) { return tc.report, nil }, nil)
		if e == nil {
			t.Errorf("case %d accepted", i)
			continue
		}
		raw, err := a.waitDelegation(id, 0)
		mustApply(t, err)
		var out struct {
			Success                bool
			Error, Report, Summary string
		}
		mustApply(t, json.Unmarshal([]byte(raw), &out))
		if out.Success || out.Report != "" || out.Summary != "" || strings.Contains(raw, "abc000") || !strings.Contains(out.Error, tc.rule) {
			t.Errorf("case %d expected safe error for %s", i, tc.rule)
		}
	}
}

func TestConsultMCPDocumentErrors(t *testing.T) {
	dir := t.TempDir()
	for i, tc := range []struct{ name, body, label string }{
		{".env", "abc000", "korumalı"},
		{"secret.key", "abc000", "korumalı"},
		{"../other.md", "abc000", "proje"},
		{"file.md", "token=abc000", "credential_assignment"},
		{"notes.txt", "abc000\x00", "UTF-8"},
		{"large.md", strings.Repeat("x", (16<<20)+1), "16 MiB"},
	} {
		if filepath.IsLocal(tc.name) {
			mustApply(t, os.WriteFile(filepath.Join(dir, tc.name), []byte(tc.body), 0600))
		}
		_, e := loadConsultFiles([]string{dir}, []string{tc.name}, nil, "")
		if e == nil || !strings.Contains(e.Error(), "belge 1") || !strings.Contains(e.Error(), tc.label) || strings.Contains(e.Error(), "abc000") || strings.Contains(e.Error(), "medya") {
			t.Errorf("document %d: %v", i, e)
		}
	}
}

func TestConsultMCPPathAndConsent(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "normal.md")
	mustApply(t, os.WriteFile(file, []byte("Bu metnin anahtar kelimesi depodur. https://example.com/docs"), 0600))
	for _, name := range []string{"normal.md", "./normal.md", file} {
		docs, e := loadConsultFiles([]string{root}, []string{name}, nil, "")
		if e != nil || len(docs) != 1 || docs[0].Name != "normal.md" {
			t.Fatal(name, e)
		}
	}
	_, err := loadConsultFiles([]string{root}, []string{file, "./normal.md"}, nil, "")
	if err == nil || !strings.Contains(err.Error(), "birden fazla") {
		t.Fatal("duplicate", err)
	}
}

func TestConsultMCPReferences(t *testing.T) {
	dir := "C:\\Users\\Örnek Ad\\AppData\\Local\\Temp\\Neon-consult-891235"
	inputs := []string{
		dir + "\\document-01.txt",
		filepath.ToSlash(dir) + "/document-01.txt",
		"file:///" + filepath.ToSlash(dir) + "/document-01.txt",
		"file:///C:/Users/%C3%96rnek%20Ad/AppData/Local/Temp/Neon-consult-891235/document-01.txt",
		"FILE:///c%3A/Users/%C3%96rnek%20Ad/AppData/Local/Temp/Neon-consult-891235/document-01.txt",
		strings.ReplaceAll(dir, "\\", "\\\\") + "\\\\document-01.txt",
		"file:///C:/Users/OTHER~1/AppData/Local/Temp/Neon-consult-891235/document-01.txt",
		"document-01.txt",
	}
	for _, v := range inputs {
		got := anonymousCitations("ilk "+v+"#L1-L4 ve https://example.org/docs", dir)
		if got != "ilk document-01#L1-L4 ve https://example.org/docs" {
			t.Errorf("alias %q", got)
		}
	}
	got := anonymousCitations(fmt.Sprintf("[ok](file:///%s/document-02.txt) %s", filepath.ToSlash(dir), dir), dir)
	if strings.Contains(got, "Neon-consult") || strings.Contains(got, "file:") || !strings.Contains(got, "document-02") {
		t.Fatal(got)
	}
	got = anonymousCitations("file:///C:/Users/other/local.md bilgi", dir)
	if strings.Contains(got, "other") || strings.Contains(got, "file:") {
		t.Fatal("unrelated local URL")
	}
	got = anonymousCitations("file:///"+filepath.ToSlash(dir)+"/document-01.txt?token=abc000", dir)
	if credentialRule(got) != "credential_assignment" {
		t.Fatal("citation obscured real credentials")
	}
}

func TestConsultMCPMediaRule(t *testing.T) {
	for _, s := range []string{"anahtar", "token", "şifre", "parola", "https://example.org/a/b/1234567890123456/guide", "https://example.com/task-very-long-public-guide", "token=\"\""} {
		if rule := credentialRule(s); rule != "" {
			t.Errorf("false positive %q -> %s", s, rule)
		}
	}
	for _, s := range []string{"https://example.org?key=abc000", "https://example.org?a=1&token=abc000", "ŞİFRE=abc000", "api_key=abc000"} {
		data, _ := json.Marshal(map[string]string{"answer": s})
		if rule := credentialRule(string(data)); rule != "credential_assignment" {
			t.Errorf("query or escaped field missed: %s", rule)
		}
	}
}

func TestConsultMCPCodeIdentifiers(t *testing.T) {
	for _, s := range []string{
		"const anahtar = e => [...e].map(k => k)",
		"  const anahtar = (id, o) => id + '|' + o.hal;",
		"D.anahtar = an; SB.ATLAS.sahip = an;",
		"if (o.anahtar === an) { return; }",
		"let token = lexer.next();",
		"token := scanner.Text()\n",
		"cevap: `o.anahtar = an` satırı",
		"anahtar: ['Platform anahtarı', \"Selin'in çantasından. Soğuk.\"],",
		"anahtar: { not: 'Kapısı duruyordur herhâlde.', c(c) { c.save(); } }",
		"IYAy8GpwIQAzsG/AIZA1gGVAMJA1sGrQMFA2oGAwTqAmoGRg",
	} {
		data, _ := json.Marshal(map[string]string{"quote": s, "answer": "ilk satır\n" + s})
		for _, form := range []string{s, string(data)} {
			if rule := credentialRule(form); rule != "" {
				t.Errorf("code rejected as %s: %q", rule, form)
			}
		}
	}
	for _, s := range []string{
		"const parola = \"kedicik\";", "const token = 'abc def';", "o.token = 'kedicik';", "if (parola === 'kedicik') {}",
		"parola = kedicik", "parola: kedicik", "db.password=kedicik", "db.password=kedicik;Server=x", "spring.datasource.password = kedicik\n",
		"const token = abc000;", "o.token = abc000;", "token := \"kedicik\"", "const token = atob('a2VkaWNpaw');", "const token = String(`kedicik`);",
		"anahtar: ['kedicik']", "anahtar: kedicik", "password: ['iki kelime']", "anahtar: { not: 'iki kelime', token: 'kedicik' }",
		"const anahtar = e => e; const parola = 'kedicik'", "D.anahtar = an; api_key=kedicik", "o.anahtar === an && x('AIza" + strings.Repeat("abc000", 5) + "')",
		"https://example.org?key=kedicik", "{\"token\":\"kedicik\"}",
		"db.password = kedicik;Server=x", "jdbc.password = kedicik; user = a", "config.password = kedicik;", "const password = kedicik;", "app.secret = kedicik;", "x.api_key = kedicik;", "o.token = kedicik;",
		"password == kedicik", "password := kedicik\n", "token := kedicik\n", "token == kedicik\n", "const anahtar = x => 'kedicik'", "const anahtar = (x) => 'kedicik'", "anahtar: ['Benim gizli sözüm burada']", "anahtar: { not: 'Benim gizli sözüm' }",
	} {
		for _, value := range []string{s, "ilk satır\n" + s, "ilk satır\t" + s} {
			data, _ := json.Marshal(map[string]string{"answer": value})
			nested, _ := json.Marshal(map[string]string{"report": string(data)})
			for _, form := range []string{value, string(data), string(nested)} {
				if credentialRule(form) == "" {
					t.Errorf("credential missed: %q", form)
				}
			}
		}
	}
}
