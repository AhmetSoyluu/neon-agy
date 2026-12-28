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

    def test_templates(self):
        self.assertEqual(len(list(kg.ISTEK_KLASORU.glob("*.txt"))), 6)
        self.assertGreater(len(kg.istek_govdesi(kg.istek_dosyasi("izle-taslak"))), 40)
        self.assertGreater(len(kg.istek_govdesi(kg.istek_dosyasi("dinle-icerik"))), 40)


if __name__ == "__main__":
    unittest.main()
