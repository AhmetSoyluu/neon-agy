"""Run with python -B -m unittest discover -s extras/kulak-goz. No account access."""
import contextlib
import io
import json
import os
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import kulak_goz as kg


class NeonMediaTests(unittest.TestCase):
    def setUp(self):
        self.temp = tempfile.TemporaryDirectory()
        self.addCleanup(self.temp.cleanup)
        self.root = Path(self.temp.name)
        self.clip = self.root / "düğün örnek & x.mp4"
        self.clip.write_bytes(b"synthetic fixture")

    def call(self, *args):
        output, error = io.StringIO(), io.StringIO()
        with contextlib.redirect_stdout(output), contextlib.redirect_stderr(error):
            code = kg.main(list(map(str, args)))
        return code, output.getvalue(), error.getvalue()

    def test_no_direct_fallback(self):
        with patch.dict(os.environ, {"NEON_KG_EXE": ""}), patch.object(kg, "arac") as path:
            self.assertRaises(kg.Hata, kg.neon_gerekli)
            path.assert_not_called()

    def test_consent_and_preparation(self):
        with patch.object(kg, "neon_iste") as worker:
            for command in [("sor", self.clip, "İçerik?"), ("izle", self.clip),
                            ("dinle", self.clip), ("izle", self.clip, "--kuru", "--gonder")]:
                self.assertEqual(self.call(*command)[0], 1)
            worker.assert_not_called()
        self.assertIn("60000", kg.okuma_araligi(60, True))
        self.assertIn("150000", kg.okuma_araligi(150, True))
        self.assertIn("1500", kg.okuma_araligi(1.5, False))

    def test_short_question_sends_only_an_anonymous_copy_to_neon(self):
        def check(neon, action, data, timeout):
            self.assertEqual((neon, action), ("neon.exe", "oku"))
            copied = Path(data["file"])
            self.assertEqual(copied.name, "girdi.mp4")
            self.assertFalse(copied.samefile(self.clip))
            self.assertNotIn(str(self.clip), data["prompt"])
            self.assertEqual(copied.read_bytes(), self.clip.read_bytes())
            self.assertIn("2450", data["prompt"])
            return {"Read": True, "Response": "mavi", "Slot": 3}
        with patch.object(kg, "neon_gerekli", return_value="neon.exe"), \
                patch.object(kg, "kaynak_bilgisi", return_value={"video": True, "sure": 2.45}), \
                patch.object(kg, "neon_iste", side_effect=check):
            code, text, _ = self.call("sor", self.clip, "Renk?", "--json", "--gonder")
        self.assertEqual(code, 0)
        result = json.loads(text)
        self.assertEqual((result["hesap"], result["yanit"], result["okundu"]), (3, "mavi", True))

    def test_reports_selected_model_after_account_change(self):
        ready = [{"ad": "model", "durum": "tamam", "zorunlu": False,
                  "ayrinti": "gemini-next-high", "cozum": ""}]
        with patch.object(kg, "kontrol_raporu", return_value=ready):
            code, out, _ = self.call("kontrol", "--json")
        self.assertEqual(code, 0)
        self.assertEqual(json.loads(out)["ozet"]["model"], "gemini-next-high")
        answer = {"Read": True, "Slot": 3, "Model": "gemini-next-medium", "Response": "mavi"}
        with patch.object(kg, "kaynak_bilgisi", return_value={"video": True, "sure": 3}), \
                patch.object(kg, "neon_iste", return_value=answer):
            result = kg.tek_cagri("neon.exe", "auto", "soru", self.root, self.clip.name, 20)
        self.assertEqual((result["hesap"], result["model"]), (3, "gemini-next-medium"))

    def test_missing_read_does_not_return_an_answer(self):
        with patch.object(kg, "kaynak_bilgisi", return_value={"video": True, "sure": 4}), \
                patch.object(kg, "neon_iste", return_value={"Read": False, "Response": "invented"}):
            report = kg.tek_cagri("neon.exe", "gemini-test", "Question", self.root, self.clip.name, 10)
        self.assertIsNone(report["yanit"])
        self.assertEqual(report["durum"], "hata")

    def test_slice_resume_after_quota_and_cache_validation(self):
        slices = [{"no": n, "dosya": f"dilim-{n:02d}.mp4",
                   "baslangic": (n - 1) * 20, "bitis": n * 20} for n in range(1, 4)]
        plan = {"klasor": str(self.root), "imza": {"test": 123}, "kaynak": str(self.clip),
                "sure": 60, "dilimler": slices, "tur": "video", "saatli": False}
        answer = json.dumps({"findings": [], "summary": "tamam"})
        good = {"Read": True, "Response": answer, "Slot": 1, "Model": "gemini-original"}
        alternate = {**good, "Model": "gemini-next", "Slot": 3}
        empty = {"Read": False, "Exhausted": True, "Error": "kota"}
        args = ("izle", self.clip, "--gonder", "--soru", "Ne gördün?")
        with patch.object(kg, "hazirla", return_value=plan), \
                patch.object(kg, "neon_gerekli", return_value="neon.exe"), \
                patch.object(kg, "kaynak_bilgisi", return_value={"video": True, "sure": 20}), \
                patch.object(kg, "neon_iste", side_effect=[good, empty, alternate, alternate, alternate]) as worker:
            self.assertEqual(self.call(*args)[0], 2)
            report = next(self.root.glob("*/bulgular.json"))
            def statuses():
                return json.loads(report.read_text(encoding="utf-8"))["dilimler"]
            self.assertEqual([s["durum"] for s in statuses()], ["tamam", "hata", "atlandi"])
            self.assertEqual(worker.call_count, 2)
            self.assertEqual(self.call(*args)[0], 0)
            self.assertEqual([s["onbellek"] for s in statuses()], [True, False, False])
            self.assertEqual(worker.call_count, 4)
            self.assertEqual([s["model"] for s in statuses()], ["gemini-original", "gemini-next", "gemini-next"])
            self.assertEqual(json.loads(report.read_text(encoding="utf-8"))["modeller"],
                             ["gemini-next", "gemini-original"])
            self.assertIn("gemini-next, gemini-original", report.with_suffix(".md").read_text(encoding="utf-8"))
            result = report.parent / "cevap-01.json"
            content = json.loads(result.read_text(encoding="utf-8"))
            content["okundu"] = False
            result.write_text(json.dumps(content), encoding="utf-8")
            self.assertEqual(self.call(*args)[0], 0)
            self.assertEqual(worker.call_count, 5)
            self.assertEqual([s["onbellek"] for s in statuses()], [False, True, True])
            self.assertEqual(json.loads(report.read_text(encoding="utf-8"))["model"], "gemini-next")
            code, message, _ = self.call(*args)
            self.assertEqual(code, 0)
            self.assertIn("0 yeni inceleme · 3 önbellekten", message)
            self.assertEqual(worker.call_count, 5)

    def silent_plan(self):
        return {"klasor": str(self.root), "imza": {"kaynak": str(self.clip), "kaynak_sessiz": True},
                "kaynak": str(self.clip), "sure": 5, "tur": "video", "saatli": False, "kaynak_sessiz": True,
                "dilimler": [{"no": 1, "dosya": "dilim-01.mp4", "baslangic": 0, "bitis": 5}]}

    def test_silent_video_gets_a_track_but_no_audio_proof(self):
        command = kg._video_dilim_komutu("ffmpeg", "a.mp4", 0, 5, kg.AYAR_VIDEO, "b.mp4", ses_yok=True)
        self.assertIn("anullsrc=r=48000:cl=stereo", command)
        self.assertIn("1:a:0", command)
        self.assertNotIn("0:a:0?", command)
        clock = kg._video_dilim_komutu("ffmpeg", "a.mp4", 0, 5, kg.AYAR_VIDEO, "b.mp4", saat="s.mp4", ses_yok=True)
        self.assertIn("2:a:0", clock)
        self.assertLess(max(i for i, x in enumerate(clock) if x == "-i"), clock.index("-filter_complex"))
        self.assertIn("0:a:0?", kg._video_dilim_komutu("ffmpeg", "a.mp4", 0, 5, kg.AYAR_VIDEO, "b.mp4"))
        plan = self.silent_plan()
        prompt = kg.istem_kur("Ne var?", "dilim-01.mp4", plan, plan["dilimler"][0])
        self.assertIn("no audio track", prompt)
        self.assertNotIn("no audio track", kg.istem_kur("Ne var?", "x.mp4", {**plan, "kaynak_sessiz": False}, plan["dilimler"][0]))
        read = {"Read": True, "Slot": 1, "Model": "gemini-test",
                "Response": json.dumps({"findings": [], "summary": "tamam"}),
                "Windows": [{"ContentLayers": ["frames", "audio"], "StartTime": 0, "EndTime": 5000}]}
        args = ("izle", self.clip, "--gonder", "--json", "--soru", "Ne var?")
        with patch.dict(os.environ, {"NEON_KG_DELEGATE": "x"}), patch.object(kg, "hazirla", return_value=plan), \
                patch.object(kg, "neon_gerekli", return_value="neon.exe"), \
                patch.object(kg, "kaynak_bilgisi", return_value={"video": True, "ses": True, "sure": 5}), \
                patch.object(kg, "neon_iste", return_value=read) as worker:
            for expected in (False, True):  # the second run takes the saved answer
                code, out, _ = self.call(*args)
                self.assertEqual(code, 0)
                part = json.loads(out)["dilimler"][0]
                self.assertEqual((part["kanit"]["ses"], part["kanit"]["kaynak_sessiz"], part["onbellek"]), (False, True, expected))
            self.assertEqual(worker.call_count, 1)

    def test_empty_slice_of_a_silent_video_is_found(self):
        def probe(video, audio):
            rows = [{"codec_type": "video", "nb_frames": video}, {"codec_type": "audio", "nb_frames": audio}]
            return patch.object(kg, "calistir", return_value=(0, json.dumps({"streams": rows})))
        with probe("0", "40"):
            self.assertTrue(kg._dilim_bos("ffprobe", "x", "video", True))
            self.assertFalse(kg._dilim_bos("ffprobe", "x", "video"))

    def test_frame_report_keeps_good_frames(self):
        def shoot(command, zaman_asimi=60):
            if command[command.index("-ss") + 1] == "1.000":
                return 1, "x\n[mov] damaged packet"
            Path(command[-1]).write_bytes(b"png")
            return 0, ""
        info = {"video": True, "ses": False, "sure": 4.0, "bicim": "mov"}
        with patch.object(kg, "ffmpeg_gerekli", return_value=("ffmpeg", "ffprobe")), \
                patch.object(kg, "kaynak_bilgisi", return_value=info), patch.object(kg, "calistir", side_effect=shoot):
            report = kg.kare_raporu(self.clip, [3, 1, 9, 0.5], self.root / "out")
        self.assertEqual([k["istenen"] for k in report["kareler"]], [0.5, 3])
        self.assertEqual((sorted(report["basarisiz"]), report["sure"]), ([1, 9], 4.0))
        self.assertTrue(report["hata"])

    def test_one_failed_download_keeps_other_frames(self):
        class Video:
            toplam = 100
        @contextlib.contextmanager
        def part(video, start, end, kind):
            if start > 50:
                raise kg.yt.BaglantiHatasi("alınamadı")
            yield self.clip
        def shoot(command, zaman_asimi=60):
            Path(command[-1]).write_bytes(b"png")
            return 0, ""
        info = {"video": True, "ses": False, "sure": 2.0, "bicim": "mov"}
        with patch.object(kg, "ffmpeg_gerekli", return_value=("ffmpeg", "ffprobe")), patch.object(kg, "youtube_kesit", part), \
                patch.object(kg, "kaynak_bilgisi", return_value=info), patch.object(kg, "calistir", side_effect=shoot):
            report = kg.kare_raporu(None, [5, 80, 200], self.root / "out", Video())
        self.assertEqual([(k["istenen"], k["an_sn"]) for k in report["kareler"]], [(5, 5)])
        self.assertEqual(sorted(report["basarisiz"]), [80, 200])

    def test_scene_scan_reports_its_limits(self):
        info = {"video": True, "ses": True, "sure": 60.0, "bicim": "mov"}
        log = lambda n: "".join(f"[Parsed_showinfo_3 @ 0] n:{i} pts_time:{i + 1}\n" for i in range(n))
        with patch.object(kg, "ffmpeg_gerekli", return_value=("ffmpeg", "ffprobe")), patch.object(kg, "kaynak_bilgisi", return_value=info):
            with patch.object(kg, "calistir", return_value=(0, log(25))):
                full = kg.sahne_tara(self.clip, bas=10)
                self.assertEqual((full["sahneler"][0], len(full["sahneler"]), full["kesildi"], full["tarandi"]), (11, 24, True, 34))
            with patch.object(kg, "calistir", return_value=(0, log(24))):
                self.assertEqual((lambda r: (r["kesildi"], r["tarandi"]))(kg.sahne_tara(self.clip, uzunluk=30)), (False, 30))
                code, out, _ = self.call("kare", self.clip, "--sahneler", "--json")
                self.assertEqual((code, len(json.loads(out))), (0, 24))  # the plain list of older versions
            with patch.object(kg, "calistir", return_value=(None, "")):
                self.assertRaisesRegex(kg.Hata, "180 saniye", kg.sahne_tara, self.clip)
            self.assertRaisesRegex(kg.Hata, "60.000", kg.sahne_tara, self.clip, bas=61)
        self.assertEqual(self.call("kare", self.clip, "1", "--baslangic", "3")[0], 1)

    def test_templates(self):
        self.assertEqual(len(list(kg.ISTEK_KLASORU.glob("*.txt"))), 6)
        self.assertGreater(len(kg.istek_govdesi(kg.istek_dosyasi("izle-taslak"))), 40)
        self.assertGreater(len(kg.istek_govdesi(kg.istek_dosyasi("dinle-icerik"))), 40)


if __name__ == "__main__":
    unittest.main()
