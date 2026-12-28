package main

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
)

func TestChecksumMatchesOnlyNamedPackage(t *testing.T) {
	right, wrong := strings.Repeat("ab", 32), strings.Repeat("12", 32)
	zip := "neon-5.0.0-windows-x64.zip"
	for _, input := range []string{right, strings.ToUpper(right) + "\n", wrong + "  other.zip\r\n" + right + " *" + zip + "\r\n", "\ufeff" + right + "\t" + zip + "\n", right + "  ./" + zip} {
		got, e := parseSHA256File([]byte(input), `C:\project\`+zip)
		if e != nil || got != right {
			t.Errorf("valid companion rejected %q %v", got, e)
		}
	}
	if got, e := parseSHA256File([]byte(right+"  Neon Setup.zip\n"), "Neon Setup.zip"); e != nil || got != right {
		t.Fatal("space in filename", e)
	}
	for _, input := range []string{
		wrong + "  other.zip", right + "  " + zip + "\n" + wrong + "  " + zip, wrong + "\n" + right,
		wrong + "  " + zip + " suffix.zip", wrong + "  ../" + zip, wrong + "  sub/" + zip, "not a hash",
	} {
		if _, e := parseSHA256File([]byte(input), zip); e == nil {
			t.Errorf("accepted wrong or ambiguous manifest %q", input)
		}
	}
}

func TestReleaseMetadataUsesExactPairAndValidVersion(t *testing.T) {
	const page = "https://github.com/AhmetSoyluu/neon-agy/releases/"
	const tag = "v5.1.7"
	const zip = "neon-5.1.7-windows-x64.zip"
	base := page + "download/" + tag + "/"
	asset := func(name, href string) object { return object{"name": name, "browser_download_url": href} }
	release := object{"tag_name": tag, "html_url": page + "tag/" + tag,
		"assets": []object{
			asset("neon-arm64.zip", base+"neon-arm64.zip"),
			asset(zip+".sha256", base+"another-file.sha256"),
			asset(zip, base+zip), asset(zip+".sha256", base+zip+".sha256"),
		}}
	parse := func() (updateInfo, bool) { b, _ := json.Marshal(release); return parseReleaseJSON(b, 123) }
	got, ok := parse()
	if !ok || got.Asset != base+zip || got.SHA256URL != base+zip+".sha256" || got.Checked != 123 {
		t.Errorf("package selection %+v", got)
	}
	release["assets"] = []object{asset(zip, base+zip), asset(zip+".sha256", page+"download/v4.0.0/"+zip+".sha256")}
	if got, ok := parse(); !ok || got.SHA256URL != "" || got.Asset != "" {
		t.Errorf("partial or crossed package pair %+v", got)
	}
	release["draft"] = true
	if _, ok := parse(); ok {
		t.Error("draft release")
	}
	delete(release, "draft")
	release["prerelease"] = true
	if _, ok := parse(); ok {
		t.Error("preview release")
	}
	delete(release, "prerelease")
	for _, bad := range []string{"v5.1.1+preview", "v9.a.0", "999.x.5", "100.2.3x", "009.2.7", "6.0.-1"} {
		release["tag_name"] = bad
		if _, ok := parse(); ok || newer(bad) {
			t.Errorf("accepted %s", bad)
		}
	}
}

func TestCachedReleaseRechecksInstalledVersion(t *testing.T) {
	a := testApp(t)
	raw := fmt.Sprintf(`{"Version":"%s","Newer":true,"Checked":123,"URL":"https://example.invalid/","Asset":"https://example.invalid/Neon.zip"}`, currentVersion)
	mustApply(t, os.WriteFile(a.updatePath(), []byte(raw), 0600))
	v := a.lastVersion()
	if v.Newer || v.URL != "" || v.Asset != "" || v.Checked != 123 {
		t.Fatal("outdated update notice or unexpected links", v)
	}
}

func TestDistributionVersion(t *testing.T) {
	if currentVersion != "6.2.1" {
		t.Fatalf("release mismatch %q", currentVersion)
	}
}

func TestDistributionCheckNeedsNoAccountOrInstalledCLI(t *testing.T) {
	t.Setenv("LOCALAPPDATA", "")
	zip := t.TempDir() + `\Neon sample.zip`
	mustApply(t, os.WriteFile(zip, []byte("hello"), 0600))
	const value = "2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824"
	mustApply(t, os.WriteFile(zip+".sha256", []byte(value+"  Neon sample.zip\n"), 0600))
	mustApply(t, dispatch([]string{"guncelle", "dogrula", zip}))
	mustApply(t, os.WriteFile(zip+".sha256", []byte(value+"  Neon sample.zip\n"+strings.Repeat(" ", (1<<20)+1)), 0600))
	if e := dispatch([]string{"guncelle", "dogrula", zip}); e == nil {
		t.Fatal("unbounded release sidecar")
	}
}
