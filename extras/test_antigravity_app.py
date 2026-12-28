"""Offline tests for the Antigravity desktop plugin. Run python -B extras/test_antigravity_app.py."""
import json
import os
import pathlib
import subprocess
import sys
import unittest
import importlib.util
from unittest.mock import patch

ROOT = pathlib.Path(__file__).resolve().parent / "antigravity-app"
APP = {"extensions": {"io.modelcontextprotocol/ui": {},
                      "com.google.antigravity/ui": {"entrypoints": ["global", "aux_pane", "file"]}}}
SPEC = importlib.util.spec_from_file_location("neon_server", ROOT / "server.py")
server = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(server)


class CommandTests(unittest.TestCase):
    def test_panel_can_plan_a_full_video_without_a_time_limit(self):
        url = "https://youtu.be/aB7cd8_Ef92"
        args = dict(source=url, mode="izle", question="--other", send=False, start=0)
        self.assertEqual(server.media_args("neon_medya", args),
                         ["kulak-goz","izle","--json","--kuru","--baslangic","0","--soru=--other","--",url])
        self.assertIn("25", server.media_args("neon_youtube", args))

    def test_invalid_or_private_inputs_do_not_run_neon(self):
        app = server.Neon()
        with patch.object(app, "run", side_effect=AssertionError("unexpected execution")):
            for source in [r"\\host\share\clip.mp4", r"\\?\C:\movie.mp4", r"C:\file.mp4:orig.mp4",
                           "https://youtube.com.evil.example", "https://user@youtube.com/",
                           r"C:\media\..\secret.txt", "file:///x", "http://127.0.0.1/x"]:
                with self.assertRaises(server.ToolError):
                    app.call("neon_medya", {"source":source,"send":True})
            with self.assertRaises(server.ToolError):
                app.call("neon_youtube", {"source":r"C:\Users\somebody\sound.mp3","send":True})
            for extra in [dict(duration=True), dict(duration=-1), dict(send="false"), dict(command="id")]:
                with self.assertRaises(server.ToolError):
                    app.call("neon_youtube", dict({"source":"https://youtu.be/aB7cd8_Ef92","send":False}, **extra))
            with self.assertRaises(server.ToolError):
                app.call("neon_sohbet", dict(message="hi",session="f"*32))

    def test_report_only_after_verified_read(self):
        for data in [dict(durum="hata",okundu=True), dict(durum="plan"),dict(durum="tamam",okundu=False)]:
            with self.assertRaises(server.ToolError):
                server.media_result(data, True)
        data = dict(durum="tamam",okundu=True,yanit="ok",dilimler=[dict(hesap=1),dict(hesap=3)])
        reply = server.media_result(data, True)
        self.assertEqual((reply["slot"],reply["verified"],reply["answer"]),(3,True,"ok"))

    def test_neon_chat_is_isolated_and_preserves_context(self):
        app = server.Neon()
        self.addCleanup(app.close)
        calls = []
        def fake(argv,cwd,*unused):
            calls.append((argv,cwd))
            return "yanıt", "Neon • Hesap 1/3\nNeon • Hesap 2/3"
        with patch.object(app, "run", side_effect=fake):
            first = app.call("neon_sohbet", dict(message="giriş"))
            second = app.call("neon_sohbet", dict(message="devam",session=first["session"]))
            third = app.call("neon_sohbet", dict(message="bağımsız"))
        self.assertEqual(first["slot"], 2)
        self.assertEqual(first["session"],second["session"])
        self.assertNotEqual(first["session"],third["session"])
        self.assertEqual(calls[1][0][0],"devam")
        self.assertEqual(calls[0][1],calls[1][1])
        self.assertNotEqual(calls[1][1],calls[2][1])
        self.assertIn("--sandbox", calls[0][0])
        self.assertIn("--disable-slash-commands", calls[0][0])

    def test_neon_switches_reported_by_cli_keep_panel_session(self):
        app = server.Neon()
        self.addCleanup(app.close)
        turns = [
            ("ilk", "Neon • Hesap 1/3"),
            ("ikinci", "Neon • Hesap 1/3\nNeon • Hesap 2/3 • 12345678 sürdürülüyor"),
            ("son", "Neon • Hesap 2/3\nNeon • Hesap 3/3 • 12345678 sürdürülüyor"),
        ]
        with patch.object(app, "run", side_effect=turns) as run:
            first = app.call("neon_sohbet", {"message": "bir"})
            second = app.call("neon_sohbet", {"message": "iki", "session": first["session"]})
            third = app.call("neon_sohbet", {"message": "üç", "session": second["session"]})
        self.assertEqual([first["slot"], second["slot"], third["slot"]], [1, 2, 3])
        self.assertEqual(first["session"], third["session"])
        self.assertEqual(len({c.args[1] for c in run.call_args_list}), 1)
        self.assertEqual([c.args[0][0] for c in run.call_args_list[1:]], ["devam", "devam"])

    def test_ui_resource_is_local_html(self):
        reply=stdio(APP, request("resources/read",dict(uri=server.UI),2))[1]["result"]["contents"][0]
        self.assertEqual(reply["mimeType"], "text/html;profile=mcp-app")
        self.assertGreater(len(reply["text"]),1000)


def request(method, params=None, number=1):
    result = dict(jsonrpc="2.0", method=method, params=params or {})
    if number is not None:
        result["id"] = number
    return result


def stdio(caps, *calls, nested=False):
    lines = [request("initialize", dict(protocolVersion="2025-11-25", capabilities=caps,
                                        clientInfo=dict(name="antigravity", version="2.42"))),
             request("notifications/initialized", number=None), *calls]
    env = dict(os.environ)
    env.pop("NEON_APP_CHILD", None)
    if nested:
        env["NEON_APP_CHILD"] = "1"
    env["NEON_APP_EXE"] = str(ROOT / "nonexistent.exe")
    data = subprocess.run([sys.executable, "-I", "-B", "-X", "utf8", str(ROOT / "server.py")],
                          input="\n".join(json.dumps(d) for d in lines) + "\n",
                          encoding="utf8", capture_output=True, timeout=10, env=env)
    if data.returncode:
        raise AssertionError(data.stderr[:300])
    return [json.loads(line) for line in data.stdout.splitlines()]


class ProtocolTests(unittest.TestCase):
    def test_only_antigravity_app_receives_neon_views(self):
        result = stdio(APP, request("tools/list", number=2), request("ping", number=3))
        self.assertEqual(len(result), 3)
        tools = {t["name"]: t for t in result[1]["result"]["tools"]}
        self.assertIn("neon_sohbet", tools)
        self.assertIn("neon_youtube", tools)
        self.assertEqual(tools["neon_medya"]["_meta"]["ui"]["visibility"], ["app"])
        self.assertEqual(tools["neon_kuyruk"]["_meta"]["ui"]["visibility"], ["app"])
        meta = tools["neon_merkez"]["_meta"]
        self.assertEqual({e["type"] for e in meta["com.google.antigravity/ui"]["entrypoints"]}, {"global","aux_pane"})
        self.assertTrue(meta["ui"]["resourceUri"].startswith("ui://"))
        self.assertEqual(result[2]["result"], {})

    def test_cli_ide_and_nested_calls_get_no_tools_or_resources(self):
        for caps, nested in [({}, False), ({"extensions": {"io.modelcontextprotocol/ui": {}}}, False), (APP, True)]:
            result = stdio(caps, request("tools/list", number=2), request("resources/list", number=3),
                           request("tools/call", {"name":"neon_durum","arguments":{}}, 4), nested=nested)
            self.assertEqual(result[1]["result"]["tools"], [])
            self.assertEqual(result[2]["result"]["resources"], [])
            self.assertIn("error", result[3])

    def test_unexpected_uris_cannot_read_files(self):
        result = stdio(APP, request("resources/read", {"uri":"file:///private"}, 2))
        self.assertIn("error", result[1])

    def test_non_app_cannot_reinitialize_as_app(self):
        result = stdio({}, request("initialize", {"capabilities":APP}, 2), request("tools/list",number=3))
        self.assertIn("error", result[1])
        self.assertEqual(result[2]["result"]["tools"], [])


class Neon42Tests(unittest.TestCase):
    def test_status_distinguishes_an_account_edit_from_low_quota(self):
        message = server.failure("hesap işlemi sürüyor. private@example.invalid kota")
        self.assertIn("hesap işlemi", message.lower())
        self.assertNotIn("kota", message.lower())
        self.assertNotIn("@", message)

    def test_positive_trace_below_one_percent_is_distinct_from_zero_and_unknown(self):
        raw = {"active": 1, "automatic": True, "ready": True, "accounts": [
            {"Slot": 1, "Ready": True, "Empty": False, "Short": " <%1 ", "Weekly": " %45 "},
            {"Slot": 2, "Ready": True, "Empty": True, "Short": "0%", "Weekly": "<1%"},
            {"Slot": 3, "Ready": False, "Empty": False, "Short": "101%", "Weekly": "<0%"},
        ]}
        result = server.status_data(raw, False)
        self.assertEqual([(a["short"], a["weekly"], a["empty"]) for a in result["accounts"]],
                         [("<1%", "45%", False), ("0%", "<1%", True), ("—", "—", False)])

    def test_dynamic_model_resolution_from_status(self):
        app = server.Neon()
        def fake_run(argv, cwd, timeout, payload=None):
            if argv == ["_kg", "kontrol"]:
                self.assertEqual(json.loads(payload), {"model": "auto"})
                raw = {"accounts": [{"Slot": 1, "Ready": True, "Empty": False, "Short": "90%", "Weekly": "80%"}],
                       "active": 1, "automatic": True, "ready": True, "resolved_model": "gemini-4.5-pro-high"}
                return json.dumps(raw), ""
            if argv == ["simge", "durum"]:
                return "hazır", ""
            return "yanıt", "Neon • Hesap 1/3"
        with patch.object(app, "run", side_effect=fake_run) as run:
            status = app.status()
            self.assertEqual(status["model"], "gemini-4.5-pro-high")
            app.call("neon_sohbet", {"message": "merhaba"})
        chat_argv = run.call_args_list[2].args[0]
        self.assertIn("gemini-4.5-pro-high", chat_argv)
        app.close()

    def test_project_dir_rejections(self):
        for bad in [r"\\server\share\repo", r"C:\repo\..\other", r"C:\Users\x\.ssh", r"C:\a:b", "relative/path", "C:\\bad\npath"]:
            with self.assertRaises(server.ToolError):
                server.project_dir(bad)

    def test_queue_pages_preserve_execution_order_and_keep_the_selected_job_visible(self):
        app = server.Neon()
        ids = [f"20261227-140000-{n:010x}" for n in range(19)]
        phases = {key: "sırada" for key in ids}
        phases[ids[0]] = "tamamlandı"
        phases[ids[5]] = "iptal"
        batches = []

        def exchange(messages):
            if messages[0][0] == "neon_status":
                return ["\n".join(key + " • " + phases[key] for key in ids)]
            self.assertLessEqual(len(messages), 8)
            batches.append([args["id"] for _, args in messages])
            return [json.dumps({"id": args["id"], "phase": phases[args["id"]]})
                    for name, args in messages if name == "neon_task_detail"]

        def listing(**options):
            return app.call("neon_kuyruk", {"project": r"C:\Projects\sample", "action": "status", **options})

        with patch.object(server, "project_dir", return_value=r"C:\Projects\sample"), \
             patch.object(app, "mcp_batch", side_effect=exchange):
            first = listing()
            waiting = [key for key in ids if phases[key] == "sırada"]
            self.assertEqual([row["id"] for row in first["tasks"]], waiting[:8])
            self.assertEqual((first["page"], first["pages"], first["total"]), (1, 3, 19))
            second = listing(page=2)
            self.assertEqual(second["tasks"][0]["position"], 9)
            third = listing(page=3)
            ordered = first["tasks"] + second["tasks"] + third["tasks"]
            self.assertEqual([row["id"] for row in ordered], waiting + [ids[5], ids[0]])
            self.assertNotIn("position", ordered[-1])
            selected = listing(id=waiting[8])
            self.assertEqual(selected["page"], 2)
            ids.remove(waiting[8])
            ids.insert(1, waiting[8])
            selected = listing(id=waiting[8], page=2)
            self.assertEqual(selected["page"], 1)
            self.assertEqual(selected["tasks"][0]["position"], 1)
            self.assertEqual(selected["tasks"][0]["id"], waiting[8])
            with self.assertRaises(server.ToolError):
                listing(page=0)
            with self.assertRaises(server.ToolError):
                listing(page=True)
            ids.clear()
            self.assertEqual(listing(page=2)["tasks"], [])
            self.assertEqual(len(batches), 5)

    def test_queue_refuses_incomplete_or_changed_task_details(self):
        app = server.Neon()
        tid = "20261227-140000-0000000001"
        base = {"project": r"C:\Projects\sample", "action": "status"}
        for details in ([], ["not-json"], ["null"], ['{"id":"another"}'],
                        [json.dumps({"id": tid, "phase": "tamamlandı"})]):
            with patch.object(server, "project_dir", return_value=base["project"]), \
                 patch.object(app, "mcp_batch", side_effect=[[tid + " • sırada"], details]):
                with self.assertRaises(server.ToolError):
                    app.call("neon_kuyruk", base)

    def test_queue_status_and_add_via_mcp_batch(self):
        app = server.Neon()
        tid = "20261227-140000-0123456789"
        calls = []
        def fake_run(argv, cwd, timeout, payload=None):
            self.assertEqual(argv, ["mcp"])
            reqs = [json.loads(line) for line in payload.splitlines() if line.strip()]
            out = []
            for req in reqs:
                if req.get("method") != "tools/call":
                    continue
                name = req["params"]["name"]
                calls.append((name, req["params"]["arguments"]))
                if name == "neon_queue":
                    text = "Sıraya eklendi • " + tid
                elif name == "neon_status":
                    text = tid + " • sırada"
                else:
                    text = json.dumps({"id": tid, "phase": "sırada", "agents": 2})
                out.append(json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": {"content": [{"type": "text", "text": text}]}}))
            return "\n".join(out), ""
        with patch.object(server, "project_dir", return_value=r"C:\Projects\demo"), patch.object(app, "run", side_effect=fake_run):
            added = app.call("neon_kuyruk", {"project": r"C:\Projects\demo", "action": "add", "task": "test ekle", "agents": 2})
            self.assertEqual(added["id"], tid)
            status = app.call("neon_kuyruk", {"project": r"C:\Projects\demo", "action": "status"})
            self.assertEqual(status["tasks"][0]["id"], tid)
            self.assertEqual(status["tasks"][0]["agents"], 2)
        self.assertEqual([c[0] for c in calls], ["neon_queue", "neon_status", "neon_task_detail"])

    def test_queue_move_and_edit_via_mcp_batch(self):
        app = server.Neon()
        tid = "20261227-140000-0123456789"
        calls = []
        def fake_run(argv, cwd, timeout, payload=None):
            self.assertEqual(argv, ["mcp"])
            reqs = [json.loads(line) for line in payload.splitlines() if line.strip()]
            out = []
            for req in reqs:
                if req.get("method") != "tools/call":
                    continue
                calls.append((req["params"]["name"], req["params"]["arguments"]))
                out.append(json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": {"content": [{"type": "text", "text": "Tamam"}]}}))
            return "\n".join(out), ""
        with patch.object(server, "project_dir", return_value=r"C:\Projects\demo"), patch.object(app, "run", side_effect=fake_run):
            moved = app.call("neon_kuyruk", {"project": r"C:\Projects\demo", "action": "move", "id": tid, "direction": "one"})
            self.assertEqual(moved["id"], tid)
            edited = app.call("neon_kuyruk", {"project": r"C:\Projects\demo", "action": "edit", "id": tid, "task": "yeni", "agents": 3})
            self.assertEqual(edited["id"], tid)
        self.assertEqual([c[0] for c in calls], ["neon_queue_move", "neon_queue_edit"])
        self.assertEqual(calls[0][1]["direction"], "one")
        self.assertEqual(calls[1][1]["agents"], 3)

    def test_queue_add_with_branch_and_version(self):
        self.assertEqual(server.VERSION, "6.0.0")
        app = server.Neon()
        calls = []
        def fake_run(argv, cwd, timeout, payload=None):
            reqs = [json.loads(line) for line in payload.splitlines() if line.strip()]
            out = []
            for req in reqs:
                if req.get("method") != "tools/call":
                    continue
                calls.append((req["params"]["name"], req["params"]["arguments"]))
                out.append(json.dumps({"jsonrpc": "2.0", "id": req["id"], "result": {"content": [{"type": "text", "text": "Sıraya eklendi • 20260417-120000-abcdef1234"}]}}))
            return "\n".join(out), ""
        with patch.object(server, "project_dir", return_value=r"C:\Projects\demo"), patch.object(app, "run", side_effect=fake_run):
            added = app.call("neon_kuyruk", {"project": r"C:\Projects\demo", "action": "add", "task": "izole dal işi", "agents": 2, "branch": True})
            self.assertEqual(added["id"], "20260417-120000-abcdef1234")
        self.assertEqual(calls[0][0], "neon_queue")
        self.assertTrue(calls[0][1]["branch"])
        self.assertEqual(calls[0][1]["agents"], 2)


if __name__ == "__main__":
    unittest.main()
