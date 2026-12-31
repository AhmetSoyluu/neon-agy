"""Offline Windows integration checks for the distributed CLI, no accounts or API access.

Run with python -B tests/claude_mcp.py [path to neon.exe].
"""
import hashlib
import json
import os
from pathlib import Path
import subprocess
import shutil
import struct
import zlib
import zipfile
import sys
import wave
import tempfile
import unittest

CLI = (Path(sys.argv.pop(1)) if len(sys.argv) > 1 else
       Path(__file__).resolve().parents[1] / "dist" / "neon.exe").resolve(strict=True)


class ClaudeMcp(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory(prefix="Neon MCP ")
        self.addCleanup(self.temp.cleanup)
        root = Path(self.temp.name).resolve()
        self.config = root / "Claude Test"
        self.project = root / "Örnek çalışma"
        self.project.mkdir()
        self.env = dict(os.environ, LOCALAPPDATA=str(root), USERPROFILE=str(root), HOME=str(root),
                        CLAUDE_CONFIG_DIR=str(self.config), GIT_CEILING_DIRECTORIES=str(root))
        for key in ("GIT_DIR", "GIT_WORK_TREE", "NEON_AGY_RUN", "NEON_KG_EXE"):
            self.env.pop(key, None)
        # The CLI discovers this sentinel but cannot launch a real provider.
        sentinel = root / "agy" / "bin" / "agy.exe"
        sentinel.parent.mkdir(parents=True)
        sentinel.write_bytes(b"offline test")

    def cli(self, *args, data="", ok=True):
        result = subprocess.run([str(CLI), *args], cwd=self.project, env=self.env,
                                input=data, capture_output=True, text=True, encoding="utf-8",
                                timeout=30, check=False)
        self.assertEqual(ok, result.returncode == 0, result.stderr)
        return result.stdout

    def rpc(self, *requests):
        requests = [dict(msg, id=i) if "id" in msg else msg for i, msg in enumerate(requests)]
        payload = "".join(json.dumps(msg) + "\n" for msg in requests)
        replies = [r for r in map(json.loads, self.cli("mcp", data=payload).splitlines()) if "id" in r]
        replies.sort(key=lambda reply: reply["id"])
        self.assertEqual([r["id"] for r in replies], [r["id"] for r in requests if "id" in r])
        self.assertTrue(all(r["jsonrpc"] == "2.0" for r in replies))
        return [r["result"] for r in replies]

    def call(self, name, **args):
        return dict(jsonrpc="2.0", id=name, method="tools/call",
                    params=dict(name=name, arguments=dict(project=str(self.project), **args)))

    def test_stdio_protocol(self):
        init, tools, ping = self.rpc(
            dict(jsonrpc="2.0", id=1, method="initialize", params=dict(protocolVersion="2025-06-18")),
            dict(jsonrpc="2.0", method="notifications/initialized"),
            dict(jsonrpc="2.0", id=2, method="tools/list"),
            dict(jsonrpc="2.0", id=3, method="ping"))
        self.assertEqual(init["serverInfo"]["name"], "neon")
        self.assertIn(init["serverInfo"]["version"], self.cli("--version"))
        self.assertEqual(ping, {})
        self.assertTrue(init["capabilities"]["tools"]["listChanged"])
        self.assertLess(len(init["instructions"]), 1900)
        self.assertIn("neon_explore", init["instructions"])
        regs = {tool["name"]: tool for tool in tools["tools"]}
        self.assertEqual(len(regs), len(tools["tools"]))
        for name in ("neon_capabilities", "neon_delegate", "neon_revise", "neon_consult",
                     "neon_media", "neon_resume", "neon_cancel", "neon_wait", "neon_read_report",
                     "neon_task_diff", "neon_status", "neon_quota", "neon_image", "neon_frame"):
            spec = regs[name]["inputSchema"]
            self.assertIn("project", spec["required"])
            self.assertFalse(spec["additionalProperties"])
            self.assertTrue(set(spec["required"]) <= set(spec["properties"]))
        self.assertTrue(regs["neon_projects"]["annotations"]["readOnlyHint"])
        self.assertNotIn("project", regs["neon_projects"]["inputSchema"].get("required",[]))
        self.assertNotIn("agents", regs["neon_media"]["inputSchema"]["properties"])
        self.assertIn("source", regs["neon_media"]["inputSchema"]["required"])
        self.assertIn("id", regs["neon_revise"]["inputSchema"]["required"])

    def test_wrong_arguments_name_the_field(self):
        self.cli("proje", "mcp", "ac")
        wrong = [("neon_wait", dict(id="a", seconds="soon"), "seconds: tam sayı gerekli"),
                 ("neon_delegate", dict(task="x", request_id="typo-0001", allowed_path=["src"]), "allowed_paths olabilir"),
                 ("neon_consult", dict(task="x", request_id="typo-0001", paths=["src"]), "neon_explore"),
                 ("neon_statu", {}, "neon_status")]
        for reply, (_, _, text) in zip(self.rpc(*(self.call(name, **args) for name, args, _ in wrong)), wrong):
            self.assertTrue(reply["isError"], reply)
            self.assertIn(text, reply["content"][0]["text"])
        line = json.dumps(self.call("neon_status")) + "\n"
        self.assertEqual(json.loads(self.cli("mcp", data="{broken\n"))["error"]["code"], -32700)
        self.assertEqual(json.loads(self.cli("mcp", data=line))["id"], "neon_status")

    def test_background_wait_command(self):
        self.start_offline()
        args = dict(task="draft01", request_id="waiting-01", max_calls=1)
        job = self.invoke("neon_consult", **args)
        self.assertFalse(any(v in (None, "", [], {}) for v in job.values()), job)
        if not job["done"]:
            self.assertNotIn("request_id", job)
            # Git Bash, not the WSL program of the same name.
            bash = next((p for p in (Path(shutil.which("git")).parents[1] / "bin" / "bash.exe",
                                     Path(shutil.which("git")).parents[2] / "bin" / "bash.exe") if p.is_file()), None)
            shells = [["powershell", "-NoProfile", "-Command", "& " + job["wait_command"]]]
            if bash:
                shells.append([str(bash), "-c", job["wait_command"]])
            for shell in shells:
                run = subprocess.run(shell, cwd=self.temp.name, env=self.env, capture_output=True,
                                     encoding="utf-8", timeout=60)
                self.assertEqual(run.returncode, 0, run.stderr)
                self.assertEqual(json.loads(run.stdout)["succeeded"], [job["id"]])
        first = self.finish(job)
        self.assertEqual(first["report"], "test response")
        slow = self.invoke("neon_consult", task="delay01", request_id="waiting-02", max_calls=1)
        row = json.loads(self.cli("bekle", str(self.project), "--biri", slow["id"], job["id"]))
        self.assertEqual((row["done"], row["until"], row["succeeded"]), (True, "any", [job["id"]]))
        self.finish(self.invoke("neon_cancel", id=slow["id"]))

    def test_enabled_projects(self):
        request = dict(jsonrpc="2.0",id=1,method="tools/call",params=dict(name="neon_projects",arguments={}))
        def projects():
            reply = self.rpc(request)[0]
            self.assertFalse(reply["isError"],reply)
            data=json.loads(reply["content"][0]["text"])
            self.assertEqual(data["unresolved_count"],0)
            return set(map(Path, data["projects"]))
        self.assertEqual(projects(),set())
        self.cli("proje","mcp","dizinle",ok=False)
        self.assertEqual(projects(),set())
        self.cli("proje","mcp","ac")
        self.cli("proje","mcp","dizinle")
        first=self.project
        self.project=first.parent/"Second"
        self.project.mkdir()
        self.assertEqual(projects(),{first})
        self.assertTrue(self.rpc(self.call("neon_capabilities"))[0]["isError"])
        self.cli("proje","mcp","ac")
        studio=first.parent/"NeonAgy"/"studio"
        snapshots={p:p.read_bytes() for p in studio.glob("*.bin")}
        self.assertEqual(projects(),{first,self.project})
        self.assertEqual(snapshots,{p:p.read_bytes() for p in studio.glob("*.bin")})
        self.cli("proje","mcp","kapat")
        self.assertEqual(projects(),{first})
        self.assertTrue(self.rpc(self.call("neon_capabilities"))[0]["isError"])

    def test_no_git_no_account_no_consent(self):
        status = self.call("neon_capabilities")
        self.assertTrue(self.rpc(status)[0]["isError"])
        self.cli("proje", "mcp", "ac")
        (self.project / "sound.wav").write_bytes(b"not media")
        media = dict(task="Listen", request_id="req-media-1", source="sound.wav", kind="audio")
        cap, local, outside, coding, no_login, ping = self.rpc(
            status, self.call("neon_media", **media),
            self.call("neon_media", **dict(media, source="../outside.wav", allow_upload=True)),
            self.call("neon_delegate", task="No checkout", request_id="req-edit-1"),
            self.call("neon_consult", task="No login", request_id="req-talk-1"),
            dict(jsonrpc="2.0", id=100, method="ping"))
        self.assertFalse(cap["isError"])
        profile = json.loads(cap["content"][0]["text"])
        self.assertFalse(profile["git_head"])
        self.assertFalse(profile["configured_slots"])
        for response in (local, outside, coding, no_login):
            self.assertTrue(response["isError"])
        self.assertIn("Google", local["content"][0]["text"])
        self.assertIn("Git", coding["content"][0]["text"])
        self.assertEqual(ping, {})
        self.cli("proje", "mcp", "kapat")
        self.assertTrue(self.rpc(status)[0]["isError"])

    def test_skill_is_user_scoped_and_does_not_change_permissions(self):
        self.config.mkdir()
        marker = self.config / "settings.json"
        marker.write_bytes(b'{"permissions":{"deny":["Bash"]}}')
        self.cli("claude", "kur")
        self.cli("claude", "durum")
        target = self.config / "skills" / "neon" / "SKILL.md"
        body = target.read_text(encoding="utf-8")
        self.assertIn("model: claude-opus-5-6", body)
        self.assertNotIn("allowed-tools:", body)
        self.assertIn("neon_media", body)
        self.assertIn("answer_status", body)
        self.assertIn("date_verified", body)
        target.write_text("user edit", encoding="utf-8")
        for action in ("kur", "kaldir"):
            self.cli("claude", action, ok=False)
        self.assertEqual(target.read_text(encoding="utf-8"), "user edit")
        self.assertEqual(marker.read_bytes(), b'{"permissions":{"deny":["Bash"]}}')

    def start_offline(self):
        root = Path(self.temp.name).resolve()
        executable = root / "agy" / "bin" / "agy.exe"
        # Build in a fresh directory. No remote module lookup or profile access.
        executable.unlink()  # replace this test’s inert sentinel
        mock = Path(__file__).resolve().parent / "testdata" / "mcp_worker.go"
        subprocess.run(["go", "build", "-buildvcs=false", "-o", str(executable), str(mock)],
                       cwd=root, env=dict(os.environ, CGO_ENABLED="0", GOPROXY="off", GOTOOLCHAIN="local"),
                       check=True, timeout=120)
        self.env["NEON_TEST_MCP_HOME"] = str(root)
        settings = root / "NeonAgy" / "profiles.json"
        settings.parent.mkdir(exist_ok=True)
        ids = [hashlib.sha256(f"test{n}@example.invalid".encode()).hexdigest() for n in (1, 2, 3)]
        settings.write_text(json.dumps(dict(accounts=ids, active=1)), encoding="utf-8")
        self.git = lambda *args: subprocess.check_output(
            ["git", *args], cwd=self.project, env=self.env, text=True, timeout=15).strip()
        self.git("init", "-q")
        self.git("config", "user.name", "Neon Test")
        self.git("config", "user.email", "test@example.invalid")
        self.git("commit", "-qm", "clean base", "--allow-empty")
        self.cli("proje", "mcp", "ac")
        self.cli("proje", "duzeltme", "0")

    def invoke(self, name, **args):
        reply = self.rpc(self.call(name, **args))[0]
        self.assertFalse(reply["isError"], reply)
        return json.loads(reply["content"][0]["text"])

    def finish(self, task):
        # A start reply is short, so the full result always comes from neon_wait.
        for _ in range(41):
            task = self.invoke("neon_wait", id=task["id"], seconds=2)
            if task["done"]:
                return task
        self.fail(f'No terminal result for {task["id"]}')

    def test_worker_failure_reconnect_and_revision(self):
        self.start_offline()
        base = self.git("rev-parse", "HEAD")
        args = dict(task="timeout01", request_id="offline-01", agents=3, max_calls=6)
        job = self.invoke("neon_delegate", **args)
        self.assertEqual(job["id"], self.invoke("neon_delegate", **args)["id"])
        failed = self.finish(job)
        self.assertFalse(failed["success"], failed)
        self.assertTrue(failed["can_resume"], failed)
        self.assertEqual(failed["workers_saved"], 2)
        resumed = self.finish(self.invoke("neon_resume", id=job["id"], request_id="continue-01"))
        self.assertTrue(resumed["success"], resumed)
        self.assertEqual(resumed["model_calls"], 6)
        self.assertEqual(resumed["test_state"], "not_found")
        self.assertEqual({e["slot"] for e in resumed["dispatches"] if e["role"] == "swarm"}, {1, 2, 3})
        self.assertEqual(sum(e["role"] == "plan" for e in resumed["dispatches"]), 1)
        self.assertEqual(sum(e.get("worker") == 2 for e in resumed["dispatches"]), 2)
        corrected = self.finish(self.invoke("neon_revise", id=job["id"], request_id="revision-01",
                                           task="correction01", max_calls=3))
        self.assertTrue(corrected["success"], corrected)
        self.assertEqual(corrected["parent_id"], job["id"])
        self.assertEqual(self.git("show", resumed["branch"] + ":alpha.txt"), "ok")
        self.assertEqual(self.git("show", corrected["branch"] + ":alpha.txt"), "corrected")
        self.assertEqual(self.git("show", corrected["branch"] + ":gamma.txt"), "ok")
        self.assertEqual(self.git("rev-parse", "HEAD"), base)
        self.assertEqual(self.git("status", "--porcelain"), "")
        self.assertIn("+corrected", self.invoke("neon_task_diff", id=corrected["id"])["patch"])

    def seed_slug(self):
        self.start_offline()
        (self.project/"slug.py").write_text("def slug(s): return s.lower().replace(' ', '-')\n")
        (self.project/"test_slug.py").write_text(
            "import unittest\nfrom slug import slug\nclass TestSlug(unittest.TestCase):\n"
            "    def test_a(self): self.assertEqual(slug('A B'),'a-b')\n"
            "    def test_b(self): self.assertEqual(slug('Z'),'z')\n"
            "    def test_c(self): self.assertEqual(slug(''),'')\n")
        self.git("add", ".")
        self.git("commit", "-qm", "root unittest")
        self.env["PYTHONNOUSERSITE"]="1"
        # Reproduce an environment without pytest on hosts that have it globally.
        isolated = Path(self.temp.name) / "python-no-packages"
        subprocess.run([sys.executable, "-I", "-B", "-m", "venv", "--without-pip", str(isolated)],
                       env=self.env, check=True, timeout=35)
        self.env["PATH"] = str(isolated/"Scripts") + os.pathsep + self.env["PATH"]

    def test_unittest_with_and_without_pytest(self):
        self.seed_slug()
        for i in range(2):
            if i:
                (self.project/"pytest.ini").write_text("[pytest]\n")
                self.git("add", "pytest.ini")
                self.git("commit", "-qm", "pytest config without dependency")
            result=self.finish(self.invoke("neon_delegate", request_id=f"slug-{i}",task="code",max_calls=5))
            self.assertTrue(result["success"],result)
            self.assertEqual(result["test_state"],"passed",result)
            self.assertEqual(result["test_count"],3)
            self.assertTrue(result["tests_passed"])
            self.assertTrue(any("unittest" in cmd for cmd in result["checks"]), result)
            self.assertEqual("python -m pytest -q" in result["checks"],bool(i))
            conflict = self.call("neon_delegate", request_id=f"slug-{i}", task="code",
                                 test_command="python -m unittest", max_calls=5)
            self.assertTrue(self.rpc(conflict)[0]["isError"])
        fixed=self.finish(self.invoke("neon_revise",id=result["id"],request_id="slug-revise",task="correction01",
                                      test_command="python -m unittest",max_calls=3))
        self.assertTrue(fixed["success"], fixed)
        self.assertEqual(fixed["checks"],["python -m unittest"])
        self.assertEqual(fixed["test_count"],3)

    def test_no_repair_on_missing_tools(self):
        self.start_offline()
        self.cli("proje", "duzeltme", "2")
        (self.project/"pytest.ini").write_text("[pytest]\n")
        (self.project/"test_sample.py").write_text("import not_installed_neon_test_fixture\n")
        self.git("add", ".")
        self.git("commit", "-qm", "missing dependency")
        result=self.finish(self.invoke("neon_delegate", request_id="env-err1",task="code",max_calls=6))
        self.assertTrue(result["success"],result)
        self.assertTrue(result["branch"])
        self.assertFalse(result["tests_passed"])
        self.assertEqual(result["test_state"],"env_error",result)
        self.assertEqual(result["model_calls"],5)
        self.assertNotIn("repair",result["calls_by_role"])

    def test_schema_effort_and_followups(self):
        self.start_offline()
        schema=dict(type="object",required=["answer"],properties={"answer":dict(type="string")},additionalProperties=False)
        args=dict(task="schema-check",effort="fast",output_schema=schema)
        done=self.finish(self.invoke("neon_consult",request_id="schema-01",max_calls=2,**args))
        self.assertTrue(done["success"],done)
        self.assertTrue(done["schema_valid"])
        self.assertEqual(done["report"],{"answer":"passed"})
        self.assertEqual((done["model_calls"],done["model"]),(2,"gemini-4-neon-low"))
        limited=self.finish(self.invoke("neon_consult",request_id="schema-02",max_calls=1,**args))
        self.assertFalse(limited["success"])
        self.assertEqual(limited["model_calls"],1)
        self.assertIs(limited["schema_valid"],False)
        self.assertEqual(limited["report"],{"answer":4})
        refused=self.rpc(self.call("neon_consult",request_id="error-01",task="bad",output_schema={"type":"object","properties":{"a":{"type":"string","$ref":"file:x"}}}))[0]
        self.assertTrue(refused["isError"])
        self.assertIn("$.properties.a.$ref",refused["content"][0]["text"])
        follow=self.finish(self.invoke("neon_revise",request_id="schema-03",id=done["id"],task="draft01",effort="deep"))
        self.assertTrue(follow["success"],follow)
        self.assertEqual(follow["model"],"gemini-pro-orchestrator-neon")

    def test_extract_document_pages(self):
        self.start_offline()
        def docx(name,second):
            with zipfile.ZipFile(self.project/name,"w",zipfile.ZIP_DEFLATED) as z:
                z.writestr("word/document.xml",'<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>First</w:t><w:br w:type="page"/><w:t>'+second+'</w:t></w:r></w:p></w:body></w:document>')
        def pdf(name,second):
            raw=b"%PDF-1.4\n";offsets=[]
            records=["<< /Type /Catalog /Pages 2 0 R >>","<< /Type /Pages /Kids [3 0 R 4 0 R] /Count 2 >>"]
            for ix in (5,6):
                records.append(f"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Resources << /Font << /F1 7 0 R >> >> /Contents {ix} 0 R >>")
            for text in ("First",second):
                stream=f"BT /F1 12 Tf 10 20 Td ({text}) Tj ET\n"
                records.append(f"<< /Length {len(stream)} >>\nstream\n{stream}endstream")
            records.append("<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
            for ix,record in enumerate(records,1):
                offsets.append(len(raw))
                raw+=f"{ix} 0 obj\n{record}\nendobj\n".encode()
            xref=len(raw);raw+=b"xref\n0 8\n0000000000 65535 f \n"
            for off in offsets:
                raw+=f"{off:010d} 00000 n \n".encode()
            raw+=f"trailer\n<< /Root 1 0 R /Size 8 >>\nstartxref\n{xref}\n%%EOF\n".encode()
            (self.project/name).write_bytes(raw)
        for ext,make in (("docx",docx),("pdf",pdf)):
            name="notes."+ext
            make(name,"Second paragraph")
            args=dict(files=[name],allow_upload=True,task="page-probe")
            job=self.finish(self.invoke("neon_consult",request_id="pages-"+ext,**args))
            self.assertTrue(job["success"],job)
            self.assertTrue(job["evidence"][0]["verified"],job)
            self.assertEqual(job["evidence"][0]["page"],2)
            check=self.finish(self.invoke("neon_explore",request_id="pages-x-"+ext,paths=[name],question="page-probe",allow_upload=True))
            self.assertTrue(check["success"],check)
            self.assertEqual(check["report"]["evidence"][0]["page"],2)
            make(name,"token=abc000")
            self.assertTrue(self.rpc(self.call("neon_consult",request_id="bad-"+ext,**args))[0]["isError"])

    def test_tracked_scope_stat_and_export(self):
        self.start_offline()
        f=self.project/"base.txt"
        f.write_text("old")
        self.git("add","base.txt")
        self.git("commit","-qm","base")
        f.write_text("staged")
        self.git("add","base.txt")
        f.write_text("latest")
        # New files belong to the working state. Ignored ones stay at home.
        (self.project/"fresh.txt").write_text("untracked")
        (self.project/"private.txt").write_text("ignored")
        (self.project/".git"/"info"/"exclude").write_text("private.txt\n")
        def snapshot():
            return (self.git("show-ref"),self.git("ls-files","-s"),self.git("diff"),self.git("diff","--cached"),
                    (self.project/".git"/"index").read_bytes(),f.read_bytes())
        before=snapshot()
        args=dict(task="tracked-check",include_uncommitted=True,max_calls=5)
        job=self.finish(self.invoke("neon_delegate",request_id="include-001",allowed_paths=["*.txt"],**args))
        self.assertTrue(job["success"],job)
        self.assertFalse(job["branch"])
        self.assertEqual(job["untracked_copied"],1)
        self.assertEqual(snapshot(),before)
        stats=self.invoke("neon_task_diff",id=job["id"],stat_only=True)
        self.assertNotIn("patch",stats)
        self.assertEqual(sum(f["added"] for f in stats["stats"]),3)
        one=self.invoke("neon_task_diff",id=job["id"],file="alpha.txt")
        self.assertIn("alpha.txt",one["patch"])
        self.assertNotIn("beta.txt",one["patch"])
        saved=self.invoke("neon_task_diff",id=job["id"],save=True)
        p=Path(saved["path"])
        self.assertEqual(hashlib.sha256(p.read_bytes()).hexdigest(),saved["sha256"])
        self.git("apply","--check",str(p))
        bad=self.finish(self.invoke("neon_delegate",request_id="include-002",allowed_paths=["alpha.txt"],**args))
        self.assertFalse(bad["success"],bad)
        self.assertIn("allowed_paths",bad["error"])
        self.assertEqual(snapshot(),before)

    def test_async_review_and_wait(self):
        self.start_offline()
        f=self.project/"base.txt"
        f.write_text("before")
        self.git("add",".");self.git("commit","-qm","old")
        f.write_text("after")
        req=self.invoke("neon_review",request_id="review-01",base="HEAD",paths=["base.txt"])
        other=self.invoke("neon_consult",request_id="second-01",task="draft01")
        ids=[req["id"],other["id"]]
        res=self.invoke("neon_wait",ids=ids,until="all",seconds=15,compact=True)
        self.assertTrue(res["done"],res)
        self.assertTrue(all(x["success"] for x in res["results"]),res)
        self.assertTrue(res["results"][0]["report"]["approved"])
        self.assertTrue(self.invoke("neon_wait",ids=ids,until="any")["done"])
        saved=self.invoke("neon_read_report",id=ids[1],save=True)
        self.assertEqual(Path(saved["path"]).read_text(),"test response")
        self.assertTrue(json.loads(self.cli("bekle",str(self.project),*ids))["done"])
        patch=self.git("diff")+"\n"
        self.project=Path(self.temp.name)/"no-repo"
        self.project.mkdir()
        self.cli("proje","mcp","ac")
        (self.project/"compare.patch").write_text(patch)
        for name,text in [("a","base"),("b","edit")]:
            (self.project/name).mkdir()
            (self.project/name/"file.txt").write_text(text)
        for i,args in enumerate([dict(patch_file="compare.patch"),dict(before_dir="a",after_dir="b")]):
            task=self.invoke("neon_review",allow_upload=True,request_id=f"review-1{i}",**args)
            done=self.finish(task)
            self.assertTrue(done["success"],done)

    def test_patch_only(self):
        self.start_offline()
        self.project=Path(self.temp.name)/"work files"
        self.project.mkdir()
        self.cli("proje","mcp","ac")
        content={"base.txt":"old\n",".env":"sensitive","secret.md":"sensitive","key.pem":"sensitive"}
        for name,body in content.items():
            (self.project/name).write_text(body)
        job=self.finish(self.invoke("neon_delegate",request_id="copy-only",task="patchOnly01",patch_only=True,max_calls=5))
        self.assertTrue(job["success"],job)
        self.assertTrue(job["patch_only"])
        self.assertEqual(job["branch"],"")
        self.assertEqual(job["files_copied"],1)
        self.assertTrue(job["patch_available"])
        diff = self.invoke("neon_task_diff",id=job["id"])
        self.assertIn("+ok", diff["patch"])
        self.assertFalse(diff["truncated"])
        subprocess.run(["git", "apply", "--check", "-"], input=diff["patch"].encode(),
                       cwd=self.project, env=self.env, check=True, timeout=10)
        self.assertFalse(job["tests_passed"])
        self.assertEqual(job["test_state"], "not_found")
        self.assertEqual({p.name:p.read_text() for p in self.project.iterdir()},content)

    def test_consult_files(self):
        self.start_offline()
        for path,body in [("long.md","Örnek " * 30000),("normal.txt","sample"),(".env","fake"),
                          ("key.pem","fake"),("secret.md","fake"),("renamed.txt","-----BEGIN PRIVATE KEY-----")]:
            (self.project/path).write_text(body,encoding="utf-8")
        args=dict(request_id="docs-001",task="draft01",files=["long.md","normal.txt"],max_calls=1)
        self.assertTrue(self.rpc(self.call("neon_consult", **args))[0]["isError"])
        args["allow_upload"]=True
        for name in [".env","key.pem","secret.md","renamed.txt","../outside.txt"]:
            self.assertTrue(self.rpc(self.call("neon_consult",**dict(args,files=[name])))[0]["isError"])
        result=self.finish(self.invoke("neon_consult", **args))
        self.assertTrue(result["success"],result)
        self.assertEqual(result["files_read"],["normal.txt"])
        self.assertEqual(result["partially_read"],[dict(file="long.md",lines=1,missing=[[1,1]])])
        self.assertEqual(result["truncated_files"],["long.md"])
        self.assertEqual(result["model_calls"],1)
        self.assertEqual(result["report"],"document review")

    def test_consult_citations(self):
        self.start_offline()
        (self.project / "short.md").write_text("One\nTwo\nThree\n", encoding="utf-8")
        args = dict(files=["short.md"], allow_upload=True, max_calls=1)
        req = self.invoke("neon_consult", request_id="cite-01", task="citation-probe", **args)
        job = self.finish(req)
        self.assertTrue(job["success"], job)
        self.assertEqual(job["files_read"], ["short.md"])
        self.assertEqual(job["model_calls"], 1)
        for value in [job["summary"], job["report"], self.invoke("neon_read_report", id=job["id"])["text"]]:
            self.assertIn("document-01", value)
            for unsafe in ("file:", "Neon-consult-", "AppData", ".txt", "short.md"):
                self.assertNotIn(unsafe, value)
        good = self.finish(self.invoke("neon_consult", request_id="cite-02", **args,
                           task="citation-probe public-url Bu metnin anahtar kelimesi depodur"))
        self.assertTrue(good["success"], good)
        self.assertIn("https://example.org/help", good["report"])
        self.assertIn("Anahtar", good["summary"])
        leak = self.finish(self.invoke("neon_consult", request_id="cite-03", **args,
                           task="citation-probe reply-leak"))
        self.assertFalse(leak["success"])
        self.assertIn("credential_assignment", leak["error"])
        self.assertNotIn("NEVER_SHOW_THIS_VALUE", json.dumps(leak))
        self.assertFalse(leak.get("report") or leak["summary"])
        self.assertTrue(self.rpc(self.call("neon_read_report",id=leak["id"]))[0]["isError"])

    def test_consult_errors(self):
        self.start_offline()
        for name in [".env", "../outside.md", "key.pem"]:
            (self.project/name).write_text("demo", encoding="utf-8")
            error = self.rpc(self.call("neon_consult", task="check", request_id="invalid-doc",
                                       files=[name], allow_upload=True))[0]
            self.assertTrue(error["isError"])
            message = error["content"][0]["text"]
            self.assertIn("belge", message.lower())
            self.assertNotIn("medya", message.lower())
        for task in ("parola=NEVER_SHOW_THIS_VALUE", "token: NEVER_SHOW_THIS_VALUE"):
            error = self.rpc(self.call("neon_consult", task=task, request_id="unsafe-input"))[0]
            self.assertTrue(error["isError"])
            self.assertIn("credential_assignment", error["content"][0]["text"])
            self.assertNotIn("NEVER_SHOW_THIS_VALUE", json.dumps(error))

    def test_stills_without_git_and_partial_reads(self):
        self.start_offline()
        self.project = Path(self.temp.name) / "No Git"
        self.project.mkdir()
        self.cli("proje", "mcp", "ac")
        def block(tag, data):
            return (struct.pack(">I", len(data)) + tag + data +
                    struct.pack(">I", zlib.crc32(tag + data)))
        for name, rgb in (("left.png", b"\xff\0\0"), ("right.png", b"\0\0\xff")):
            png = (b"\x89PNG\r\n\x1a\n" +
                   block(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)) +
                   block(b"tEXt", b"Comment\x00fixture-private-metadata") +
                   block(b"IDAT", zlib.compress(b"\x00"+rgb)) + block(b"IEND", b""))
            (self.project / name).write_bytes(png)
        cap = self.invoke("neon_capabilities")
        self.assertFalse(cap["git_head"])
        self.assertIn("png", cap["media"]["images"])
        args = dict(kind="image", task="compare fixtures", source="left.png", score_max=10,
                    additional_sources=["right.png"], request_id="stills-01", max_calls=1)
        self.assertTrue(self.rpc(self.call("neon_media", **args))[0]["isError"])
        args["allow_upload"] = True
        job = self.finish(self.invoke("neon_media", **args))
        self.assertTrue(job["success"], job)
        self.assertEqual(job["model_calls"], 1)
        verdict = job["report"]
        self.assertEqual([row["score"] for row in verdict["images"]], [8.5, 6])
        self.assertTrue(all(row["read"] for row in verdict["images"]))
        self.assertEqual(job["id"], self.invoke("neon_media", **args)["id"])
        compared = self.finish(self.invoke("neon_image", question="compare", files=["left.png","right.png"],
                                         request_id="native-image", allow_upload=True, max_calls=1))
        self.assertTrue(compared["success"], compared)
        self.assertEqual([r["evidence"] for r in compared["report"]["images"]], ["red", "blue"])
        rubric=dict(files=["left.png","right.png"], allow_upload=True, max_calls=1, criteria=["face","eyes"], pass_score=9.25, score_max=10, reference_index=1)
        blind=self.finish(self.invoke("neon_image",question="grade",request_id="blind-1",**rubric))
        self.assertTrue(blind["success"], blind)
        res=blind["report"]
        self.assertFalse(res["passed"])
        self.assertFalse(res["images"][0]["passed"])
        self.assertEqual(res["images"][1]["criteria"][1]["status"],"not_visible")
        self.assertNotIn("score",res["images"][1]["criteria"][1])
        follow=self.finish(self.invoke("neon_revise",task="check again",request_id="blind-2",id=blind["id"],allow_upload=True,max_calls=1))
        self.assertTrue(follow["success"],follow)
        self.assertNotIn("passed",follow["report"])  # a plain question gives no new verdict
        self.assertNotIn("passed",follow)
        missing=self.finish(self.invoke("neon_image",question="missing-row",request_id="blind-3",**rubric))
        self.assertFalse(missing["success"],missing)
        self.assertEqual((missing["result_state"],missing["passed"]),("partial",False))
        self.assertEqual(missing["images"][0]["scores"],{"face":10})
        self.assertIn("eyes",missing["images"][0]["missing"][0])
        args["additional_sources"], args["source"] = ["left.png"], "right.png"
        self.assertTrue(self.rpc(self.call("neon_media", **args))[0]["isError"])
        partial = self.finish(self.invoke("neon_media", **dict(args, task="partial-test", request_id="stills-02")))
        self.assertFalse(partial["success"], partial)
        self.assertEqual(partial["model_calls"], 1)
        self.assertEqual([(r["file"],r.get("score"),r.get("status")) for r in partial["images"]],
                         [("right.png",8.5,None),("left.png",None,"invalid")])

    def paint(self, path, rgb):
        def block(tag, data):
            return struct.pack(">I", len(data)) + tag + data + struct.pack(">I", zlib.crc32(tag + data))
        path.write_bytes(b"\x89PNG\r\n\x1a\n" + block(b"IHDR", struct.pack(">IIBBBBB", 1, 1, 8, 2, 0, 0, 0)) +
                         block(b"IDAT", zlib.compress(b"\x00" + rgb)) + block(b"IEND", b""))

    def test_image_set_from_approved_folder_and_fix(self):
        self.start_offline()
        self.cli("proje", "mcp", "ac")
        shots = Path(self.temp.name) / ".scratch"
        shots.mkdir()
        files = [shots / f"shot-{n:02}.png" for n in range(1, 13)]
        for n, path in enumerate(files, 1):
            self.paint(path, b"\xff\0\0" if n in (3, 11) else bytes((0, 200, n)))
        args = dict(question="scripted-set Compare shot-03.png with the others", files=list(map(str, files)), criteria=["eyes"],
                    pass_score=7.5, score_max=10, reference_index=1, allow_upload=True, request_id="set-01")
        outside = self.rpc(self.call("neon_image", **args))[0]
        self.assertTrue(outside["isError"])
        self.assertIn("klasor ekle", outside["content"][0]["text"])
        self.cli("proje", "mcp", "klasor", "ekle", str(shots))
        job = self.finish(self.invoke("neon_image", **args))
        self.assertTrue(job["success"], job)
        self.assertEqual((job["passed"], job["groups"], job["groups_done"], job["model_calls"]), (False, 2, 2, 2))
        self.assertEqual([r["index"] for r in job["images"] if not r["passed"]], [3, 11])
        self.assertEqual(job["images"][10]["file"], ".scratch/shot-11.png")
        self.assertNotIn("shot-", json.dumps(job["report"]))
        brief = subprocess.run([str(CLI), "bekle", str(self.project), job["id"]], env=self.env, cwd=self.project,
                               capture_output=True, text=True, encoding="utf-8", timeout=30, check=True)
        self.assertFalse(json.loads(brief.stdout)["results"][0]["passed"])
        detail = self.invoke("neon_task_detail", id=job["id"])
        self.assertEqual((detail["question"], len(detail["inputs"]["files"])), (args["question"], 12))
        plain = self.finish(self.invoke("neon_revise", id=job["id"], task="Which one is warm?", request_id="set-02", allow_upload=True))
        self.assertTrue(plain["success"], plain)
        self.assertNotIn("passed", plain)
        for n in (3, 11):
            self.paint(files[n - 1], b"\0\xf0\0")
        stale = self.rpc(self.call("neon_revise", id=job["id"], task="again", request_id="set-03", allow_upload=True))[0]
        self.assertTrue(stale["isError"])
        self.assertIn("shot-03.png", stale["content"][0]["text"])
        fixed = self.finish(self.invoke("neon_revise", id=job["id"], task="Fixed both", request_id="set-04", allow_upload=True,
                                        files=[str(files[2]), str(files[10])]))
        self.assertTrue(fixed["success"], fixed)
        self.assertEqual((fixed["passed"], fixed["pass_score"], fixed["model_calls"]), (True, 7.5, 1))
        self.assertEqual([(d["file"], d["criteria"][0]["change"]) for d in fixed["delta"][:2]],
                         [(".scratch/shot-03.png", 3), (".scratch/shot-11.png", 3)])

    def test_silent_video_is_judged_by_its_picture(self):
        exe = self.local_ffmpeg()
        self.start_offline()
        (Path(self.temp.name) / "missing-read").touch()
        for name, length in (("quiet", 5), ("other", 4)):
            subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", f"testsrc2=s=320x180:r=10:d={length}", name + ".mp4"],
                           env=self.env, cwd=self.project, check=True, timeout=25)
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=4", "-f", "lavfi", "-i",
                        "sine=duration=4", "loud.mp4"], env=self.env, cwd=self.project, check=True, timeout=25)
        args = dict(task="offline", allow_upload=True, max_calls=2)
        job = self.finish(self.invoke("neon_media", request_id="quiet-01", source="quiet.mp4", kind="video", **args))
        self.assertTrue(job["success"], job)
        proof = job["report"]["dilimler"][0]["kanit"]
        self.assertEqual((proof["ses"], proof["goruntu"], proof["kaynak_sessiz"]), (False, True, True))
        self.assertLessEqual(abs(proof["sure_ms"] - 5000), 300)
        self.assertIs(job["audio"], False)
        self.assertEqual((job["sampling"]["height"], job["sampling"]["model_fps"]), (360, 1))
        self.assertIn("smoothness", job["not_reliable"])
        strict = self.finish(self.invoke("neon_media", request_id="quiet-02", source="quiet.mp4", kind="audio", **args))
        self.assertFalse(strict["success"], strict)
        self.assertEqual(strict["model_calls"], 0)
        self.assertIn("ses izi yok", strict["error"])
        pair = self.finish(self.invoke("neon_media", request_id="quiet-03", source="loud.mp4", additional_sources=["quiet.mp4"], kind="video", **args))
        self.assertTrue(pair["success"], pair)
        self.assertEqual((pair["audio"], pair["silent_sources"], pair["model_calls"]), (True, [2], 1))
        # The helper reads the same approved folders as the program, alone and side by side.
        folder = Path(self.temp.name) / ".kayit"
        folder.mkdir()
        shutil.copy(self.project / "loud.mp4", folder / "take.mp4")
        far = dict(args, source=str(folder / "take.mp4"))
        self.assertTrue(self.rpc(self.call("neon_media", request_id="quiet-05", kind="audio", **far))[0]["isError"])
        self.cli("proje", "mcp", "ac")
        self.cli("proje", "mcp", "klasor", "ekle", str(folder))
        heard = self.finish(self.invoke("neon_media", request_id="quiet-05", kind="audio", **far))
        self.assertTrue(heard["success"], heard)
        both = self.finish(self.invoke("neon_media", request_id="quiet-06", kind="video", additional_sources=["loud.mp4"], **far))
        self.assertTrue(both["success"], both)
        # Longer than one turn, so the slice loop with its checkpoint is used too.
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", "color=s=128x72:r=1:d=275", "-c:v", "libx264", "long.mp4"],
                       env=self.env, cwd=self.project, check=True, timeout=35)
        long = self.finish(self.invoke("neon_media", request_id="quiet-04", source="long.mp4", kind="video", **args))
        self.assertTrue(long["success"], long)
        self.assertEqual([d["kanit"]["kaynak_sessiz"] for d in long["report"]["dilimler"]], [True, True])

    def local_ffmpeg(self):
        private = Path(os.environ.get("LOCALAPPDATA", "")) / "NeonAgy" / "tools" / "ffmpeg" / "bin"
        self.env["PATH"] = str(private) + os.pathsep + self.env["PATH"]
        exe = shutil.which("ffmpeg", path=self.env["PATH"])
        if not exe:
            self.skipTest("FFmpeg unavailable")
        return exe

    def make_explore_tree(self):
        self.start_offline()
        box=self.project/"kabul"/"proje"/"mod05"
        box.mkdir(parents=True)
        for i in range(240):
            (box/f"dosya_{i:03}.py").write_text(f"def demo_{i}():\n    return {i}\n")
        (box/"dosya_137.py").write_text("# ...\n"*25+"def kargo_ucreti(ada):\n    return 92 if ada else 58\n")
        (box/"unsafe.py").write_text("token=NO_UPLOAD_MARK")
        (box/".env").write_text("NO_UPLOAD_MARK")
        return dict(allow_upload=True,question="Teslimat bedeli hesabı hangi dosyada ve satırda? Adada farklı mı?",
                    paths=["kabul/proje/mod05"],max_calls=3)

    def test_explore_large_subtree(self):
        args=self.make_explore_tree()
        outside=self.project/"other"
        outside.mkdir()
        for i in range(16100):
            (outside/f"{i}.py").touch()
        narrow=self.finish(self.invoke("neon_explore",request_id="narrow-scope",**args))
        self.assertTrue(narrow["success"],narrow.get("error"))
        broad=self.finish(self.invoke("neon_explore",request_id="big-scope",**dict(args,paths=[])))
        self.assertEqual(broad["model_calls"],0)
        self.assertFalse(broad["success"])
        self.assertFalse(broad.get("error"))
        self.assertTrue(broad["needs_paths"])
        self.assertEqual(broad["phase"],"tamamlandı")  # terminal status for history and cleanup
        self.assertEqual(broad["answer_status"],"partial")
        self.assertTrue(self.rpc(self.call("neon_revise",id=broad["id"],task="follow",request_id="retry-broad"))[0]["isError"])
        self.assertEqual(broad.get("largest_folders",[None])[0],{"path":"other","entries":16100})
        outside.rename(self.project/"backups")
        again=self.finish(self.invoke("neon_explore",request_id="skip-backup",**dict(args,paths=[])))
        self.assertTrue(again["success"],again.get("error"))

    def test_explore_planning_and_evidence(self):
        args=self.make_explore_tree()
        job=self.finish(self.invoke("neon_explore",request_id="plan-tr",**args))
        self.assertTrue(job["success"],job.get("error"))
        self.assertEqual(job.get("answer_status"),"found")
        self.assertEqual(job["model_calls"],2)
        ev=job["report"]["evidence"][0]
        self.assertEqual((ev["file"],ev["line_start"],ev["verified"]),("kabul/proje/mod05/dosya_137.py",26,True))
        self.assertEqual(job["files_read_count"],len(job["files_read"]))
        self.assertEqual(job["files_total"],242)
        probe=dict(args,question="blank-probe",max_calls=3)
        partial=self.finish(self.invoke("neon_explore",request_id="plan-again",**probe))
        self.assertEqual(partial["model_calls"],3)
        self.assertEqual(partial.get("answer_status"),"partial")
        self.assertGreater(partial["files_read_count"],8)
        none=self.finish(self.invoke("neon_explore",request_id="none-single",**dict(probe,paths=["kabul/proje/mod05/dosya_003.py"])))
        self.assertEqual(none.get("answer_status"),"not_found_in_scope")
        self.assertEqual(none["model_calls"],1)

    def test_explore_more_after_partial_proof(self):
        args=dict(self.make_explore_tree(),question="two-facts")
        job=self.finish(self.invoke("neon_explore",request_id="two-facts-1",**args))
        self.assertTrue(job["success"],job.get("error"))
        self.assertEqual(job["model_calls"],3)
        self.assertEqual(job["search_rounds"],2)
        report=job["report"]
        proofs=[(Path(ev["file"]).name,ev["line_start"]) for ev in report["evidence"] if ev["verified"]]
        self.assertEqual(proofs,[("dosya_137.py",26),("dosya_203.py",1)])
        self.assertIn("dosya_137.py",report["answer"])
        self.assertIn("dosya_203.py",report["answer"])
        self.assertNotIn("document-01",report["answer"])
        short=self.finish(self.invoke("neon_explore",request_id="two-facts-2",**dict(args,max_calls=2)))
        self.assertEqual(short["model_calls"],2)
        self.assertEqual(short["answer_status"],"partial")
        self.assertTrue(short["report"]["evidence"][0]["verified"])

    def test_explore_read_all(self):
        args=dict(self.make_explore_tree(),question="blank-probe",read_all=True)
        job=self.finish(self.invoke("neon_explore",request_id="read-all-1",**args))
        self.assertTrue(job["success"],job.get("error"))
        self.assertEqual((job["model_calls"],job["windows_read"],job["windows_total"]),(1,240,240))
        self.assertEqual(job["files_read_count"],240)
        self.assertEqual(job["refused_files"],[dict(file="kabul/proje/mod05/unsafe.py",rule="credential_assignment",lines=[1])])
        self.assertEqual(job["answer_status"],"partial")  # one file was refused
        long="".join(f"satir {i} {'x'*200}\n" for i in range(12000))
        (self.project/"uzun.log").write_text(long)
        args["paths"]=["uzun.log"]
        job=self.finish(self.invoke("neon_explore",request_id="read-all-2",**args))
        self.assertTrue(job["success"],job.get("error"))
        self.assertEqual((job["model_calls"],job["calls_by_role"]["explore_merge"]),(3,1))
        self.assertEqual(job["report"]["answer"],"merged")
        self.assertLess(job["windows_read"],job["windows_total"])
        self.assertEqual(job["files_read"],[])
        self.assertEqual(job["partially_read"][0]["file"],"uzun.log")
        self.assertEqual(job["partially_read"][0]["missing"][-1][1],12000)
        saved=self.invoke("neon_read_report",id=job["id"],save=True)
        export=json.loads(Path(saved["path"]).read_text(encoding="utf-8"))
        self.assertEqual(export["partially_read"],job["partially_read"])
        follow=self.finish(self.invoke("neon_revise",id=job["id"],task="blank-probe",request_id="read-all-3",allow_upload=True,max_calls=1))
        self.assertTrue(follow["success"],follow.get("error"))
        self.assertEqual(follow["answer_status"],"partial")

    def test_explore_skips_and_save(self):
        args=self.make_explore_tree()
        job=self.finish(self.invoke("neon_explore",request_id="skip-save",**dict(args,max_calls=1)))
        self.assertLessEqual(len(job.get("skipped_files",[])),10)
        groups=job["skipped_by_reason"]
        self.assertEqual(groups["secret"]["count"],1)
        self.assertEqual(groups["protected"]["count"],1)
        self.assertGreaterEqual(groups["not_selected"]["count"],232)
        self.assertLessEqual(max(len(g["files"]) for g in groups.values()),10)
        compact=self.invoke("neon_wait",id=job["id"],compact=True)
        self.assertFalse(any(v in (None,"",[],{}) for v in compact.values()))
        self.assertLess(len(json.dumps(compact,ensure_ascii=False).encode()),4000)
        saved=self.invoke("neon_read_report",id=job["id"],save=True)
        text=Path(saved["path"]).read_text(encoding="utf-8")
        self.assertNotIn("NO_UPLOAD_MARK",text)
        export=json.loads(text)
        self.assertEqual(len(export["skipped_files"])+len(job["files_read"]),242)
        self.assertEqual(export["skip_ranges"][0],dict(reason="secret",start=0,count=1))
        self.assertTrue(export["skipped_files"][0].endswith("unsafe.py"))

    def test_scoped_noop_explained(self):
        self.start_offline()
        job=self.finish(self.invoke("neon_delegate",request_id="noop-01",task="stay-in-scope",allowed_paths=["src/**"],max_calls=5))
        self.assertFalse(job["success"])
        self.assertIn("allowed_paths",job.get("error",""))
        self.assertFalse(job.get("branch"))

    def test_explore_and_follow_up(self):
        self.start_offline()
        self.project = Path(self.temp.name)/"no git"
        self.project.mkdir()
        self.cli("proje","mcp","ac")
        for i in range(210):
            (self.project/f"dummy{i}.go").write_text("package example")
        target = self.project/"zz.go"
        target.write_text("package example\nfunc PricingDelta() {}\n")
        (self.project/"danger.go").write_text("token=abc000")
        args=dict(question="PricingDelta",request_id="explore-1")
        self.assertTrue(self.rpc(self.call("neon_explore", **args))[0]["isError"])
        job=self.finish(self.invoke("neon_explore",allow_upload=True,**args))
        self.assertTrue(job["success"], job)
        self.assertIn("danger.go",job["skipped_files"])
        ev=job["report"]["evidence"][0]
        self.assertEqual((ev["verified"],ev["file"],ev["line_start"]),(True,"zz.go",2))
        follow=dict(id=job["id"],task="Explain it",request_id="follow-1")
        self.assertTrue(self.rpc(self.call("neon_revise",**follow))[0]["isError"])
        next_job=self.finish(self.invoke("neon_revise",allow_upload=True,**follow))
        self.assertTrue(next_job["success"],next_job)
        target.write_text("changed")
        follow["request_id"]="follow-2"
        stale=self.finish(self.invoke("neon_revise",allow_upload=True,**follow))
        self.assertFalse(stale["success"])
        self.assertEqual(stale["model_calls"],0)
        self.assertIn("değişti",stale["error"])

    def test_compare_and_slice(self):
        exe=self.local_ffmpeg()
        self.start_offline()
        (Path(self.temp.name)/"missing-read").touch()
        for i in (1,2):
            subprocess.run([exe,"-v","error","-f","lavfi","-i",f"sine=frequency={300*i}:duration=5","-ar","16000",f"{i}.wav"],env=self.env,cwd=self.project,timeout=20,check=True)
        req=dict(task="compare",kind="audio",start_seconds=0.325,duration_seconds=3.25,allow_upload=True,max_calls=3)
        for a,b in [(1,2),(2,1)]:
            job=self.finish(self.invoke("neon_media",request_id=f"slice-0{a}",source=f"{a}.wav",additional_sources=[f"{b}.wav"],**req))
            self.assertTrue(job["success"], job)
            self.assertEqual(job["model_calls"],1)
            rows=job["report"]["sources"]
            self.assertEqual([x["index"] for x in rows],[1,2])
            for row in rows:
                proof=row["report"]["dilimler"][0]["kanit"]
                self.assertEqual((proof["kaynak_baslangic_ms"],proof["kaynak_bitis_ms"]),(325,3575))
                self.assertTrue(row["read"] and proof["ses"])

        full=self.finish(self.invoke("neon_media",request_id="full-joint-1",source="1.wav",additional_sources=["2.wav"],task="compare",kind="audio",allow_upload=True,max_calls=1))
        self.assertTrue(full["success"], full)
        self.assertEqual(full["model_calls"],1)
        self.assertEqual([r["report"]["dilimler"][0]["kanit"]["kaynak_bitis_ms"] for r in full["report"]["sources"]],[5000,5000])

        follow=self.finish(self.invoke("neon_revise",task="check again",request_id="audio-again",id=full["id"],allow_upload=True,max_calls=1))
        self.assertTrue(follow["success"],follow)
        self.assertEqual(len(follow["report"]["sources"]),2)
        missing=self.finish(self.invoke("neon_media",request_id="joint-gap",source="1.wav",additional_sources=["2.wav"],task="partial-proof",kind="audio",allow_upload=True,max_calls=1))
        self.assertFalse(missing["success"], missing)
        self.assertIn("kaynak 2",missing["error"])
        for i in (3,4):
            subprocess.run([exe,"-v","error","-f","lavfi","-i",f"sine=frequency={200*i}:duration={i}","-ar","16000",f"{i}.wav"],env=self.env,cwd=self.project,timeout=20,check=True)
        four=self.finish(self.invoke("neon_media",request_id="full-joint-4",source="1.wav",additional_sources=["2.wav","3.wav","4.wav"],task="compare",kind="audio",allow_upload=True,max_calls=1))
        self.assertTrue(four["success"], four)
        self.assertEqual([r["report"]["dilimler"][0]["kanit"]["kaynak_bitis_ms"] for r in four["report"]["sources"]],[5000,5000,3000,4000])

    def test_research_source_proof(self):
        self.start_offline()
        good=self.finish(self.invoke("neon_research",question="offline-example",request_id="web-read",max_calls=1))
        self.assertTrue(good["success"],good)
        self.assertEqual(good["report"]["claims"][0]["date"],"2026-12-28")
        bad=self.finish(self.invoke("neon_research",question="missing-page",request_id="web-unopened",max_calls=1))
        self.assertFalse(bad["success"],bad)
        unresolved=bad["report"]
        self.assertEqual(unresolved["claims"],[])
        self.assertTrue(unresolved["rejected"][0]["reason"])

    def test_media_resume(self):
        exe = self.local_ffmpeg()
        self.start_offline()
        self.project = Path(self.temp.name)/"without git"
        self.project.mkdir()
        self.cli("proje","mcp","ac")
        (Path(self.temp.name)/"missing-read").touch()
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", "color=s=128x72:r=1:d=275",
                        "-f","lavfi","-i","sine=sample_rate=8000:duration=275",
                        "-c:v","libx264","-c:a","aac","shot.mp4"], env=self.env, cwd=self.project, check=True, timeout=35)
        args = dict(task="resume proof", source="shot.mp4", kind="video", allow_upload=True)
        partial=self.finish(self.invoke("neon_media",request_id="resume-01",max_calls=1,**args))
        self.assertFalse(partial["success"],partial)
        self.assertEqual(partial["model_calls"],1)
        self.assertEqual(partial["saved_chunks"],1,partial)
        self.assertTrue(partial["resume_needs_budget"],partial)
        job=partial["id"]
        self.assertTrue(self.rpc(self.call("neon_resume",id=job,request_id="no-budget"))[0]["isError"])
        source=self.project/"shot.mp4"
        stat=source.stat()
        os.utime(source, ns=(stat.st_atime_ns,stat.st_mtime_ns-2000000000))
        changed=self.finish(self.invoke("neon_resume",id=job,request_id="changed-source",max_calls=2))
        self.assertFalse(changed["success"],changed)
        self.assertEqual(changed["model_calls"],1)
        os.utime(source, ns=(stat.st_atime_ns,stat.st_mtime_ns))
        resume=dict(id=job,request_id="continue-01",max_calls=2)
        done=self.finish(self.invoke("neon_resume",**resume))
        self.assertTrue(done["success"],done)
        self.assertEqual(done["model_calls"],2)
        self.assertEqual(len(done["dispatches"]),2)
        self.assertEqual(done["saved_chunks"],0)
        pieces=done["report"]["dilimler"]
        self.assertEqual([p["onbellek"] for p in pieces],[True,False])
        self.assertTrue(all(p["kanit"]["ses"] and p["kanit"]["goruntu"] and p["okundu"] for p in pieces))
        self.assertEqual(self.invoke("neon_resume",**resume)["model_calls"],2)
        self.assertEqual([p.name for p in self.project.iterdir()],["shot.mp4"])

    def test_audio_resume_after_reader_error(self):
        self.local_ffmpeg()
        self.start_offline()
        (Path(self.temp.name)/"missing-read").touch()
        with wave.open(str(self.project/"long.wav"), "wb") as wav:
            wav.setparams((1, 2, 8000, 0, "NONE", "uncompressed"))
            wav.writeframes(bytes(2*8000*640))
        task = self.invoke("neon_media", task="interrupt02", kind="audio", source="long.wav",
                           allow_upload=True, request_id="audio-resume", max_calls=3)
        failed = self.finish(task)
        self.assertFalse(failed["success"], failed)
        self.assertTrue(failed["can_resume"], failed)
        self.assertFalse(failed["resume_needs_budget"])
        self.assertEqual((failed["model_calls"], failed["saved_chunks"]), (2, 1))
        partial = failed["report"]
        self.assertEqual([r["okundu"] for r in partial["dilimler"]], [True, False])
        self.assertTrue(all(2 not in r["dilim"] for r in partial["bulgular"]))
        board = next((Path(self.temp.name)/"NeonAgy"/"studio").glob("*.bin"))
        self.assertNotIn(b"verified read", board.read_bytes())
        done = self.finish(self.invoke("neon_resume", id=task["id"], request_id="audio-retry"))
        self.assertTrue(done["success"], done)
        self.assertEqual((done["model_calls"], done["call_limit"]), (3,3))
        chunks = done["report"]["dilimler"]
        self.assertEqual([r["onbellek"] for r in chunks], [True, False])
        self.assertTrue(all(r["kanit"]["ses"] and not r["kanit"]["goruntu"] for r in chunks))

    def test_scene_colour_transition(self):
        exe=self.local_ffmpeg()
        self.cli("proje","mcp","ac")
        for name,colors,expected in [("rgb",["red","green","blue"],[4,8]),("solid",["red"]*3,[])]:
            args=[exe,"-v","error"]
            for color in colors:
                args+=["-f","lavfi","-i",f"color={color}:s=320x180:r=10:d=4"]
            subprocess.run(args+["-filter_complex","[0:v][1:v][2:v]concat=n=3:v=1:a=0",name+".mp4"],cwd=self.project,env=self.env,check=True,timeout=25)
            scan=self.invoke("neon_frame",source=name+".mp4",detect_scenes=True)
            self.assertEqual(scan["scenes"],expected)
            self.assertEqual(scan["model_calls"],0)
        for v in [-1,0,1.2]:
            self.assertTrue(self.rpc(self.call("neon_frame",source="rgb.mp4",detect_scenes=True,scene_threshold=v))[0]["isError"])

    def test_contact_sheet_and_cleanup(self):
        exe=self.local_ffmpeg()
        self.cli("proje","mcp","ac")
        subprocess.run([exe,"-v","error","-f","lavfi","-i","color=black:s=320x180:r=10:d=1",
                        "-f","lavfi","-i","color=white:s=320x180:r=10:d=1","-filter_complex",
                        "[0:v][1:v]concat=n=2:v=1:a=0","cut.mp4"],cwd=self.project,env=self.env,check=True,timeout=25)
        scan=self.invoke("neon_frame",source="cut.mp4",detect_scenes=True)
        self.assertIn(1.0,scan["scenes"])
        report=self.invoke("neon_frame",source="cut.mp4",seconds_list=[1.25,0.25,0.26],contact_sheet=True,output_dir="stills")
        self.assertEqual([v["seconds"] for v in report["frames"]],[1.25,0.25,0.26])
        sheet=Path(report["contact_sheet"])
        self.assertTrue(sheet.is_file())
        extra=sheet.with_name("personal.png");extra.write_bytes(b"keep")
        preview=self.invoke("neon_frame",cleanup="preview")
        self.assertEqual(len(preview["files"]),4)
        self.assertTrue(self.rpc(self.call("neon_frame",cleanup="delete",cleanup_id="wrong"))[0]["isError"])
        changed=Path(report["frames"][0]["path"]);changed.write_bytes(b"changed")
        replaced=Path(report["frames"][1]["path"])
        copy=sheet.with_name("replacement.png")
        copy.write_bytes(replaced.read_bytes())
        copy.replace(replaced)
        removed=self.invoke("neon_frame",cleanup="delete",cleanup_id=preview["cleanup_id"])
        self.assertTrue(replaced.exists())
        self.assertEqual((len(removed["files"]),removed["skipped"]),(2,2))
        self.assertTrue(changed.exists() and extra.exists() and not sheet.exists())
        for a in [dict(output_dir="../outside",seconds=1),dict(seconds_list=[0.01]*25)]:
            self.assertTrue(self.rpc(self.call("neon_frame",source="cut.mp4",**a))[0]["isError"])

    def test_frame(self):
        exe = self.local_ffmpeg()
        self.cli("proje", "mcp", "ac")
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=2",
                        "shot.mp4"], env=self.env, cwd=self.project, check=True, timeout=20)
        frame = self.invoke("neon_frame", source="shot.mp4", seconds=1.25)
        self.assertEqual((frame["model_calls"],frame["seconds"],frame["width"],frame["height"]), (0,1.25,320,180))
        output = Path(frame["path"])
        self.assertTrue(output.is_relative_to(self.project))
        self.assertTrue(output.read_bytes().startswith(b"\x89PNG"))
        for args in [dict(seconds=-1), dict(seconds=5), {}, dict(seconds=1,source="../shot.mp4")]:
            args.setdefault("source","shot.mp4")
            self.assertTrue(self.rpc(self.call("neon_frame", **args))[0]["isError"])
        self.assertEqual(list(self.project.rglob("*.png")), [output])

    def test_one_bad_time_does_not_lose_the_frames(self):
        exe = self.local_ffmpeg()
        self.cli("proje", "mcp", "ac")
        folder = Path(self.temp.name) / ".kayit"
        folder.mkdir()
        self.cli("proje", "mcp", "klasor", "ekle", str(folder))
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i", "testsrc2=s=320x180:r=10:d=2", str(folder / "shot.mp4")],
                       env=self.env, cwd=self.project, check=True, timeout=20)
        source = str(folder / "shot.mp4")
        got = self.invoke("neon_frame", source=source, seconds_list=[1.25, 9, 0.5, 2], contact_sheet=True, output_dir=str(folder / "out [1]"))
        self.assertEqual([f["seconds"] for f in got["frames"]], [1.25, 0.5, 1.85])  # the last frame starts at 1.9
        self.assertEqual(got["frames"][2]["requested_seconds"], 2)
        self.assertEqual((got["failed_seconds"], got["video_seconds"]), ([9], 2))
        self.assertIn("dışında", got["failure"])
        self.assertTrue(Path(got["contact_sheet"]).is_relative_to(folder))
        preview = self.invoke("neon_frame", cleanup="preview")
        self.assertEqual(len(preview["files"]), 4)
        self.assertEqual(len(self.invoke("neon_frame", cleanup="delete", cleanup_id=preview["cleanup_id"])["files"]), 4)
        self.assertFalse(list(folder.rglob("*.png")))
        none = self.rpc(self.call("neon_frame", source=source, seconds_list=[7, 8]))[0]
        self.assertTrue(none["isError"])
        self.assertIn("Video 2 saniye", none["content"][0]["text"])
        (self.project / "broken.mp4").write_bytes(b"not a video at all" * 40)
        broken = self.rpc(self.call("neon_frame", source="broken.mp4", seconds=1))[0]
        self.assertTrue(broken["isError"])
        text = broken["content"][0]["text"]
        self.assertIn("broken.mp4", text)
        self.assertRegex(text, "(?i)invalid data|moov")
        self.assertNotIn(self.temp.name, text)
        self.assertEqual(list(self.project.glob("neon-frame-*")), [])

    def test_scene_scan_says_where_it_stopped(self):
        exe = self.local_ffmpeg()
        self.cli("proje", "mcp", "ac")
        # 30 one second scenes give 29 cuts.
        subprocess.run([exe, "-v", "error", "-f", "lavfi", "-i",
                        "color=black:s=160x90:r=10:d=30,geq=lum='if(mod(floor(T),2),235,16)':cb=128:cr=128", "cuts.mp4"],
                       env=self.env, cwd=self.project, check=True, timeout=25)
        first = self.invoke("neon_frame", source="cuts.mp4", detect_scenes=True)
        self.assertEqual((first["scenes"], first["truncated"], first["scanned_until"]), (list(range(1, 25)), True, 24))
        rest = self.invoke("neon_frame", source="cuts.mp4", detect_scenes=True, start_seconds=first["scanned_until"])
        self.assertEqual((rest["scenes"], rest["truncated"], rest["scanned_until"]), (list(range(25, 30)), False, 30))
        part = self.invoke("neon_frame", source="cuts.mp4", detect_scenes=True, start_seconds=2.5, duration_seconds=3)
        self.assertEqual((part["scenes"], part["truncated"], part["scanned_until"], part["video_seconds"]), ([3, 4, 5], False, 5.5, 30))
        for bad in (dict(detect_scenes=True, start_seconds=40), dict(seconds=1, start_seconds=1)):
            self.assertTrue(self.rpc(self.call("neon_frame", source="cuts.mp4", **bad))[0]["isError"])

    def test_media_output_policy(self):
        self.local_ffmpeg()
        self.start_offline()
        (Path(self.temp.name) / "missing-read").touch()
        with wave.open(str(self.project / "sound.wav"), "wb") as wav:
            wav.setparams((1, 2, 16000, 0, "NONE", "uncompressed"))
            wav.writeframes(bytes(2 * 119536))
        args = dict(source="sound.wav", kind="audio", allow_upload=True, max_calls=1)
        good = self.finish(self.invoke("neon_media", request_id="safe-01", **args,
                           task="plain-proof Anahtar kelime nedir? https://example.org/docs"))
        self.assertTrue(good["success"], good)
        self.assertIn("https://example.org/info", json.dumps(good["report"]))
        self.assertIn("Anahtar", good["summary"])
        # A paid answer loses the matching line only, and the slice is not stored.
        bad = self.finish(self.invoke("neon_media", request_id="unsafe-02", **args, task="reject-proof"))
        self.assertTrue(bad["success"], bad["error"])
        self.assertEqual(bad["withheld_lines"], 1)
        self.assertNotIn("NEVER_SHOW_THIS_VALUE", json.dumps(bad))
        self.assertEqual(bad["saved_chunks"], 0)

    def test_audio_preparation_and_incomplete_read(self):
        self.local_ffmpeg()
        self.start_offline()
        with wave.open(str(self.project / "sound.wav"), "wb") as wav:
            wav.setparams((1, 2, 16000, 0, "NONE", "uncompressed"))
            wav.writeframes(bytes(2 * 119536))
        args = dict(task="offline", source="sound.wav", kind="audio", allow_upload=True)
        job = self.finish(self.invoke("neon_media", request_id="media-01", max_calls=2, **args))
        self.assertTrue(job["success"], job)
        self.assertEqual(len(job["dispatches"]), 2)
        self.assertNotIn("bad partial read", json.dumps(job["report"]))
        piece = job["report"]["dilimler"][0]
        self.assertEqual(piece["ozet"], "verified read")
        self.assertTrue(piece["kanit"]["ses"])
        self.assertFalse(piece["kanit"]["goruntu"])
        self.assertEqual(piece["kanit"]["kaynak_bitis_ms"], 7471)
        self.assertLessEqual(abs(piece["kanit"]["sure_ms"] - 7471), 40)
        (Path(self.temp.name) / "missing-read").unlink()
        limited = self.finish(self.invoke("neon_media", request_id="media-02", max_calls=1, **args))
        self.assertFalse(limited["success"], limited)
        self.assertEqual(limited["model_calls"], 1)
        self.assertNotIn("bad partial read", json.dumps(limited.get("report", "")))

    def test_overlapping_code_requests_keep_both_ids(self):
        self.start_offline()
        jobs = [self.invoke("neon_delegate", task="code", agents=3, request_id=f"concurrent-{n}",
                            max_calls=5) for n in (1, 2)]
        done = [self.finish(job) for job in jobs]
        for job in done:
            self.assertTrue(job["success"], job)
            self.assertEqual(job["model_calls"], 5)
        self.assertNotEqual(done[0]["branch"], done[1]["branch"])
        self.assertEqual(self.git("status", "--porcelain"), "")

    def test_cancel_only_requested_job(self):
        self.start_offline()
        slow = self.invoke("neon_consult", task="delay01", request_id="cancel-01")
        fast = self.invoke("neon_consult", task="draft01", request_id="normal-01")
        self.assertTrue(self.rpc(self.call("neon_wait", id=fast["id"], seconds=181))[0]["isError"])
        self.assertTrue(self.invoke("neon_wait", id=fast["id"], seconds=180)["done"])
        for _ in range(15):
            slow = self.invoke("neon_wait", id=slow["id"], seconds=1)
            if slow.get("dispatches"):
                break
        self.assertTrue(slow["dispatches"], slow)
        live = self.invoke("neon_wait", id=slow["id"], compact=True)
        self.assertEqual(set(live), {"id", "phase", "done", "model_calls", "wait_command"})
        self.assertFalse(live["done"])
        stopped = self.finish(self.invoke("neon_cancel", id=slow["id"]))
        self.assertFalse(stopped["success"], stopped)
        self.assertTrue(stopped["cancel_requested"], stopped)
        self.assertEqual(stopped["phase"], "iptal")
        result = self.finish(fast)
        self.assertTrue(result["success"], result)
        self.assertEqual(result["report"], "test response")
        final = self.invoke("neon_wait", id=fast["id"], compact=True, seconds=180)
        self.assertTrue(final["done"])
        self.assertNotIn("summary", final)
        self.assertEqual(final["report"], result["report"])


if __name__ == "__main__":
    unittest.main(verbosity=2)
