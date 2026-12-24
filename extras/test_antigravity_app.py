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


if __name__ == "__main__":
    unittest.main()
