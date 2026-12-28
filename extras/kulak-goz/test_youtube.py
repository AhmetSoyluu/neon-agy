"""Public-link path. No real network, profile or installed application required."""
import contextlib
import io
import json
import subprocess
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import kulak_goz as kg

ID = "aB7cd8_Ef92"
URL = "https://www.youtube.com/watch?v=" + ID
SHORT = "https://youtu.be/" + ID + "?si=discard&t=1m23s"


def window(start, end, *layers):
    return dict(StartTime=start, EndTime=end, ContentLayers=list(layers) or ["frames", "audio"])


class YouTubeTests(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.root = Path(temp.name)
        self.downloads = []
        self.metadata = dict(id=ID, duration=2122, live_status="not_live", availability="public", age_limit=0)
        self.tools = []

    def process(self, cmd, **kwargs):
        self.tools.append(cmd)
        self.assertEqual(cmd[-2:], ["--", URL])
        self.assertNotIn("discard", str(cmd))
        for flag in ("--no-playlist", "--ignore-config", "--no-plugin-dirs"):
            self.assertIn(flag, cmd)
        if "--simulate" in cmd:
            return subprocess.CompletedProcess(cmd, 0, json.dumps(self.metadata), "")
        directory = Path(kwargs["cwd"])
        section = cmd[cmd.index("--download-sections") + 1]
        self.downloads.append((section, directory))
        (directory / "kaynak.mp4").write_bytes(b"example")
        return subprocess.CompletedProcess(cmd, 0, ID, "")

    def call(self, *args, worker=None, probe=None, process=None):
        stdout, stderr = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(stdout), contextlib.redirect_stderr(stderr), \
                patch.object(kg, "arac", side_effect=lambda name: str(self.root / name)), \
                patch.object(kg, "neon_gerekli", return_value="neon.exe"), \
                patch.object(kg, "neon_iste", side_effect=worker or AssertionError("unexpected model call")), \
                patch.object(kg, "kaynak_bilgisi", return_value=probe or dict(sure=25, ses=True, video=True, bicim="mov")), \
                patch.object(subprocess, "run", side_effect=process or self.process):
            try:
                code = kg.main(list(map(str, args)))
            except SystemExit as exc:
                code = exc.code
        return code, stdout.getvalue(), stderr.getvalue()

    def test_public_link_reaches_neon_as_verified_clip_not_path_or_text(self):
        self.metadata["duration"] = 108
        def question(neon, action, data, timeout):
            self.assertEqual((neon, action), ("neon.exe", "oku"))
            self.assertEqual(Path(data["file"]).name, "girdi.mp4")
            self.assertEqual(Path(data["file"]).read_bytes(), b"example")
            self.assertNotIn(ID, data["prompt"])
            self.assertIn("Renk?", data["prompt"])
            return {"Read": True, "Slot": 2, "Response": "Mavi",
                    "Windows": [window(12000, 25000), window(0, 12000)]}
        code, output, error = self.call("sor", SHORT, "Renk?", "--gonder", "--json", worker=question)
        self.assertEqual(code, 0, error)
        result = json.loads(output)
        self.assertEqual((result["okundu"], result["hesap"], result["yanit"]), (True, 2, "Mavi"))
        self.assertEqual((result["baslangic"], result["bitis"]), (83, 108))
        self.assertEqual(result["kanit"]["sure_ms"], 25000)
        self.assertEqual(self.downloads[0][0], "*83-108")
        self.assertFalse(self.downloads[0][1].exists())

    def test_plan_normalizes_single_links_and_limits_time(self):
        for link in (SHORT, URL + "&list=x&t=83s", "youtube.com/shorts/" + ID + "#t=83",
                     "https://m.youtube.com/watch?v=" + ID + "&t=83", "https://youtube.com/live/" + ID + "?t=83",
                     "https://www.youtube-nocookie.com/embed/" + ID + "?start=83"):
            with self.subTest(link=link):
                code, output, error = self.call("izle", link, "--sure", "0:25", "--kuru", "--json")
                self.assertEqual(code, 0, error)
                result = json.loads(output)
                self.assertEqual((result["kaynak"], result["baslangic"], result["bitis"]), (URL, 83, 108))
                self.assertEqual(result["istek_sayisi"], 1)
        self.assertEqual(self.downloads, [])

    def test_full_length_and_override(self):
        for action, count in [("izle", 10), ("dinle", 4)]:
            code, output, error = self.call(action, SHORT, "--baslangic", "0", "--json", "--kuru")
            self.assertEqual(code, 0, error)
            result = json.loads(output)
            self.assertEqual((result["baslangic"], result["bitis"], result["istek_sayisi"]), (0, 2122, count))
        self.assertFalse(self.downloads)

    def test_rejects_malformed_links_and_other_hosts_before_network(self):
        for bad in (URL.replace("www.youtube.com", "youtube.com.example.org"),
                    URL.replace("www.", "user@"), URL.replace("www.youtube.com", "localhost"),
                    URL.replace("youtube.com", "youtube.com:80"), URL + "&v=" + ID,
                    "https://youtube.com/playlist?list=something", "https://youtu.be/not-an-id",
                    URL + "&t=tomorrow", "https://youtube.com/redirect?q=" + URL, URL + "\nxyz",
                    "file://localhost/path", "https://youtu.be/" + ID + "/other"):
            code, _, error = self.call("izle", bad, "--kuru")
            self.assertEqual(code, 1, bad)
            self.assertNotIn("Dosya bulunamadı", error)
        self.assertEqual(self.tools, [])

    def test_denied_media_is_never_sent_and_secrets_are_not_echoed(self):
        for field, value in (("id", "another-id"), ("live_status", "is_live"), ("duration", None),
                             ("availability", "private"), ("age_limit", 18)):
            code, _, _ = self.call("izle", SHORT)
            self.assertEqual(code, 1)
            self.assertEqual(self.tools, [])
            with patch.dict(self.metadata, {field: value}):
                code, _, error = self.call("sor", SHORT, "Renk?", "--gonder", "--sure", "25")
                self.assertEqual(code, 1, error)
            self.assertFalse(self.downloads)
            self.tools.clear()
        def failed(cmd, **kwargs):
            return subprocess.CompletedProcess(cmd, 1, "", "HTTP Error 403 https://secret.invalid/?token=secret")
        code, out, err = self.call("izle", SHORT, "--kuru", process=failed)
        self.assertEqual(code, 1)
        self.assertNotIn("secret", out + err)
        self.assertIn("403", err)

    def test_truncated_and_silent_clips_fail_closed_and_are_removed(self):
        for info in [dict(sure=25, ses=False, video=True, bicim="mov"),
                     dict(sure=25, ses=True, video=True, ses_sure=1, bicim="mov"),
                     dict(sure=25, ses=True, video=True, video_sure=12, bicim="mov"),
                     dict(sure=3, ses=True, video=True, bicim="mov")]:
            code, _, error = self.call("sor", SHORT, "Ses?", "--sure", "25", "--gonder", probe=info)
            self.assertEqual(code, 1, error)
            self.assertFalse(self.downloads[-1][1].exists())

    def test_invalid_ranges_do_not_start_a_download(self):
        for args in (("--baslangic", "35:22"), ("--sure", "-5"), ("--sure", "nan"),
                     ("--baslangic", "1:80"), ("--sure", "0"), ("--sure", "100:00")):
            code, _, _ = self.call("izle", URL, "--gonder", *args)
            self.assertEqual(code, 1, args)
        self.assertFalse(self.downloads)

    def test_resume_only_downloads_missing_sections_and_adjusts_original_clock(self):
        answer = json.dumps({"summary": "özet", "findings": [{"t": "0:04", "note": "olay", "type": "ses"}]})
        ok = {"Read": True, "Response": answer, "Slot": 3, "Windows": [window(0, 40000)]}
        empty = {"Read": False, "Error": "kota", "Exhausted": True}
        args = ("izle", SHORT, "--sure", "75", "--dilim", "40", "--ortusme", "5", "--gonder",
                "--json", "--is", self.root, "--soru", "Ne oldu?")
        info = dict(sure=40, ses=True, video=True, bicim="mov")
        with patch.object(kg, "hazirla", side_effect=self.prepared):
            code, output, err = self.call(*args, worker=[ok, empty], probe=info)
            self.assertEqual(code, 2, err)
            self.assertFalse(json.loads(output)["okundu"])
            code, output, err = self.call(*args, worker=[ok], probe=info)
        self.assertEqual(code, 0, err)
        report = json.loads(output)
        self.assertEqual([d["onbellek"] for d in report["dilimler"]], [True, False])
        self.assertEqual([b["an_sn"] for b in report["bulgular"]], [87, 122])
        self.assertEqual([b["baglanti"] for b in report["bulgular"]], [URL + "&t=87s", URL + "&t=122s"])
        written = Path(report["rapor"]).read_text(encoding="utf-8")
        self.assertIn("[1:27](" + URL + "&t=87s)", written)
        self.assertIn("[2:02](" + URL + "&t=122s)", written)
        self.assertEqual([d[0] for d in self.downloads], ["*83-123", "*118-158", "*118-158"])
        self.assertTrue(all(not d.exists() for _, d in self.downloads))
        self.assertFalse(list(self.root.rglob("*.mp4")))
        self.assertTrue(Path(report["rapor"]).is_file())

    @staticmethod
    def prepared(src, directory, tur, ayar, **kwargs):
        out = Path(directory) / tur
        out.mkdir()
        (out / "dilim-01.mp4").write_bytes(b"normalized")
        return {"klasor": str(out), "dilimler": [{"dosya": "dilim-01.mp4"}]}

    def test_delegation_retries_a_missing_layer_once_and_rejects_gaps(self):
        args = ("izle", SHORT, "--sure", "25", "--is", self.root, "--json", "--gonder")
        missing = dict(Slot=1, Read=True, Windows=[window(0, 13000), window(14000, 25000)],
                       Response='{"findings":[],"summary":"untrusted"}')
        full = dict(Slot=2, Read=True, Windows=[window(0, 25000)],
                    Response='{"findings":[],"summary":"verified"}')
        with patch.dict(kg.os.environ, {"NEON_KG_DELEGATE": "test"}), patch.object(kg, "hazirla", side_effect=self.prepared):
            code, output, err = self.call(*args, worker=[missing, full])
            self.assertEqual(code, 0, err)
            self.assertNotIn("untrusted", output)
            piece = json.loads(output)["dilimler"][0]
            self.assertEqual(piece["ozet"], "verified")
            self.assertEqual(piece["kanit"]["kaynak_bitis_ms"] - piece["kanit"]["kaynak_baslangic_ms"], 25000)
            code, output, _ = self.call(*args, "--yeniden", worker=[missing, missing])
            self.assertNotEqual(code, 0)
            self.assertNotIn("untrusted", output)
            self.assertFalse(json.loads(output)["okundu"])

    def test_audio_only_plan_distinguishes_clock_from_source_visuals(self):
        args = ("dinle", SHORT, "--sure", "25", "--is", self.root, "--json", "--gonder")
        with patch.object(kg, "hazirla", side_effect=self.prepared):
            code, output, err = self.call(*args, worker=[dict(Slot=2, Read=True, Windows=[window(0, 25000)],
                                                               Response='{"findings":[],"summary":"özet"}')])
        self.assertEqual(code, 0, err)
        evidence = json.loads(output)["dilimler"][0]["kanit"]
        self.assertTrue(evidence["ses"])
        self.assertFalse(evidence["goruntu"])
        self.assertTrue(evidence["zaman_gostergesi"])

    def test_long_question_gets_a_readable_answer_without_json_flag(self):
        args = ("sor", URL, "İçerik?", "--sure", "465", "--is", self.root, "--gonder")
        ok = dict(Slot=3, Read=True, Windows=[window(0, 240000)],
                  Response='{"findings":[],"summary":"örnek özet"}')
        with patch.object(kg, "hazirla", side_effect=self.prepared):
            code, output, err = self.call(*args, worker=[ok, ok],
                                          probe=dict(sure=240, ses=True, video=True, bicim="mov"))
        self.assertEqual(code, 0, err)
        self.assertEqual(output.count("örnek özet"), 2)
        self.assertIn("3:45-7:45", output)

    def test_kare_uses_absolute_times_and_never_calls_model(self):
        def frame(src, anlar, hedef, *args, **kwargs):
            self.assertTrue(src.is_file())
            self.assertEqual(anlar, [1.0, 3.0])
            self.assertEqual(kwargs["ofset"], 84)
            return [{"an": "1:25", "an_sn": 85}, {"an": "1:27", "an_sn": 87}]
        with patch.object(kg, "kare_cikar", side_effect=frame):
            code, out, err = self.call("kare", URL, "1:25", "1:27", "--is", self.root, "--json",
                                       probe=dict(sure=4, ses=False, video=True, bicim="mov"))
        self.assertEqual(code, 0, err)
        self.assertEqual([d["an_sn"] for d in json.loads(out)], [85, 87])
        self.assertEqual(self.downloads[0][0], "*84-88")
        self.assertFalse(self.downloads[0][1].exists())

    def test_frames_cannot_mix_up_two_youtube_sources(self):
        report = self.root / "wrong.json"
        report.write_text(json.dumps({"kaynak": "https://www.youtube.com/watch?v=Abcdefghijk",
                                      "bulgular": [{"an_sn": 10}]}), encoding="utf-8")
        code, _, error = self.call("kare", URL, "--bulgular", report, "--is", self.root)
        self.assertEqual(code, 1)
        self.assertIn("farklı", error)
        self.assertFalse(self.downloads)

    def test_read_without_both_complete_layers_never_claims_success(self):
        for intervals in ([], [window(0, 25000, "frames")], [window(0, 25000, "audio")],
                          [window(0, 10000), window(13000, 25000)], [window(5000, 25000)],
                          [window(0, 15000), window(0, 15000)], [window(0, 25000, "text")]):
            with self.subTest(intervals=intervals):
                worker = [dict(Slot=1, Read=True, Response="unverified answer", Windows=intervals)]
                code, output, err = self.call("sor", SHORT, "Renk?", "--gonder", "--json", "--sure", "25",
                                              worker=worker)
                self.assertEqual(code, 2, err)
                self.assertNotIn("unverified answer", output)
                self.assertFalse(json.loads(output)["okundu"])
                self.assertFalse(self.downloads[-1][1].exists())


if __name__ == "__main__":
    unittest.main()
