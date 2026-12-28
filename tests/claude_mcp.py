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
        payload = "".join(json.dumps(msg) + "\n" for msg in requests)
        replies = list(map(json.loads, self.cli("mcp", data=payload).splitlines()))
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
        for _ in range(40):
            if task["done"]:
                return task
            task = self.invoke("neon_wait", id=task["id"], seconds=2)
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
        self.assertEqual(result["files_read"],args["files"])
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
        verdict = json.loads(job["report"])
        self.assertEqual([row["score"] for row in verdict["images"]], [8.5, 6])
        self.assertTrue(all(row["read"] for row in verdict["images"]))
        self.assertEqual(job["id"], self.invoke("neon_media", **args)["id"])
        compared = self.finish(self.invoke("neon_image", question="compare", files=["left.png","right.png"],
                                         request_id="native-image", allow_upload=True, max_calls=1))
        self.assertTrue(compared["success"], compared)
        self.assertEqual([r["evidence"] for r in json.loads(compared["report"])["images"]], ["red", "blue"])
        args["additional_sources"], args["source"] = ["left.png"], "right.png"
        self.assertTrue(self.rpc(self.call("neon_media", **args))[0]["isError"])
        partial = self.finish(self.invoke("neon_media", **dict(args, task="partial-test", request_id="stills-02")))
        self.assertFalse(partial["success"], partial)
        self.assertFalse(partial.get("report"))
        self.assertEqual(partial["model_calls"], 1)

    def local_ffmpeg(self):
        private = Path(os.environ.get("LOCALAPPDATA", "")) / "NeonAgy" / "tools" / "ffmpeg" / "bin"
        self.env["PATH"] = str(private) + os.pathsep + self.env["PATH"]
        exe = shutil.which("ffmpeg", path=self.env["PATH"])
        if not exe:
            self.skipTest("FFmpeg unavailable")
        return exe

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
        pieces=json.loads(done["report"])["dilimler"]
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
        partial = json.loads(failed["report"])
        self.assertEqual([r["okundu"] for r in partial["dilimler"]], [True, False])
        self.assertTrue(all(2 not in r["dilim"] for r in partial["bulgular"]))
        board = next((Path(self.temp.name)/"NeonAgy"/"studio").glob("*.bin"))
        self.assertNotIn(b"verified read", board.read_bytes())
        done = self.finish(self.invoke("neon_resume", id=task["id"], request_id="audio-retry"))
        self.assertTrue(done["success"], done)
        self.assertEqual((done["model_calls"], done["call_limit"]), (3,3))
        chunks = json.loads(done["report"])["dilimler"]
        self.assertEqual([r["onbellek"] for r in chunks], [True, False])
        self.assertTrue(all(r["kanit"]["ses"] and not r["kanit"]["goruntu"] for r in chunks))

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
        self.assertIn("https://example.org/info", good["report"])
        self.assertIn("Anahtar", good["summary"])
        bad = self.finish(self.invoke("neon_media", request_id="unsafe-02", **args, task="reject-proof"))
        self.assertFalse(bad["success"])
        self.assertIn("credential_assignment", bad["error"])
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
        self.assertNotIn("bad partial read", job["report"])
        piece = json.loads(job["report"])["dilimler"][0]
        self.assertEqual(piece["ozet"], "verified read")
        self.assertTrue(piece["kanit"]["ses"])
        self.assertFalse(piece["kanit"]["goruntu"])
        self.assertEqual(piece["kanit"]["kaynak_bitis_ms"], 7471)
        self.assertLessEqual(abs(piece["kanit"]["sure_ms"] - 7471), 40)
        (Path(self.temp.name) / "missing-read").unlink()
        limited = self.finish(self.invoke("neon_media", request_id="media-02", max_calls=1, **args))
        self.assertFalse(limited["success"], limited)
        self.assertEqual(limited["model_calls"], 1)
        self.assertNotIn("bad partial read", limited.get("report", ""))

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
        self.assertEqual(set(live), {"id", "phase", "done", "model_calls"})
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
