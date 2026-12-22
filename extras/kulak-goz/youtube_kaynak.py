"""Select a single public YouTube video and fetch only the requested interval."""
from __future__ import annotations

import json
import math
import re
import subprocess
import tempfile
from dataclasses import dataclass
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

_HOSTS = {"youtube.com", "www.youtube.com", "m.youtube.com", "music.youtube.com"}
_SHORT = {"youtu.be", "www.youtu.be"}
_EMBED = {"youtube-nocookie.com", "www.youtube-nocookie.com"}
_BILGI = "%(.{id,duration,live_status,availability,age_limit})j"
_VIDEO = ("b[ext=mp4][height<=480][protocol=https]/"
          "bv[ext=mp4][height<=480][protocol=https]+ba[ext=m4a][protocol=https]/"
          "b[ext=mp4][height<=720][protocol=https]")
_SES = "ba[ext=m4a][protocol=https]/" + _VIDEO
_KARE = "bv[ext=mp4][height<=1080][protocol=https]/" + _VIDEO


class BaglantiHatasi(Exception):
    """Only messages suitable for the caller. Never return signed URLs or raw stderr."""


def zaman(metin):
    """A bounded, unambiguous timestamp from a link or CLI flag."""
    s = metin.strip().lower().replace(",", ".")
    if len(s) <= 24:
        if re.fullmatch(r"(?:[0-9]+:)?(?:[0-5]?[0-9]:)?[0-5]?[0-9](?:\.[0-9]{1,3})?", s):
            parca = s.split(":")
            if len(parca) <= 3 and all(float(v) < 60 for v in parca[1:]):
                return sum(float(v) * 60 ** n for n, v in enumerate(reversed(parca)))
        m = re.fullmatch(r"(?:([0-9]+)h)?(?:([0-9]+)m)?(?:([0-9]+(?:\.[0-9]{1,3})?)s)?", s)
        if m and s:
            h, dakika, sn = m.groups("0")
            return int(h) * 3600 + int(dakika) * 60 + float(sn)
        if re.fullmatch(r"[0-9]+(?:\.[0-9]{1,3})?", s):
            return float(s)
    raise BaglantiHatasi("Geçersiz zaman. Saniye, 1:23 veya 1h2m3s biçimini kullanın.")


@dataclass(frozen=True)
class Baglanti:
    kimlik: str
    baslangic: float

    @property
    def url(self):
        return "https://www.youtube.com/watch?v=" + self.kimlik


def ayristir(girdi):
    """Local paths stay local. Only the canonical video ID can reach the downloader."""
    s = str(girdi).strip()
    if re.match(r"^[a-zA-Z]:[/\\]", s):
        return None
    if s.split("/", 1)[0].lower() in _HOSTS | _SHORT | _EMBED and "/" in s:
        s = "https://" + s
    if not re.match(r"^(?:[a-zA-Z][a-zA-Z0-9+.-]*:)?//", s) and not s.lower().startswith(("http:", "https:")):
        return None
    hata = BaglantiHatasi("Tek bir YouTube video bağlantısı verin. Kanal, liste, yönlendirme ve diğer siteler desteklenmiyor.")
    if len(s) > 4096 or "\\" in s or re.search(r"[\x00-\x20\x7f]", s):
        raise hata
    try:
        url = urlsplit(s)
        host = url.netloc.lower()
        q = parse_qs(url.query, keep_blank_values=True, max_num_fields=48)
        frag = parse_qs(url.fragment, keep_blank_values=True, max_num_fields=8)
    except ValueError:
        raise hata from None
    if url.scheme not in ("https", "http") or host not in _HOSTS | _SHORT | _EMBED:
        raise hata
    yol = url.path.removesuffix("/").split("/")
    if host in _HOSTS and yol == ["", "watch"] and len(q.get("v", [])) == 1:
        kimlik = q["v"][0]
    elif host in _SHORT and len(yol) == 2 and "v" not in q:
        kimlik = yol[1]
    elif len(yol) == 3 and "v" not in q and (
            (host in _HOSTS and yol[1] in ("shorts", "embed", "live", "v"))
            or (host in _EMBED and yol[1] == "embed")):
        kimlik = yol[2]
    else:
        raise hata
    if not re.fullmatch(r"[A-Za-z0-9_-]{11}", kimlik):
        raise hata
    anlar = q.get("t", []) + q.get("start", []) + frag.get("t", [])
    if len(anlar) > 1:
        raise BaglantiHatasi("Bağlantıda birden fazla başlangıç zamanı var.")
    return Baglanti(kimlik, zaman(anlar[0]) if anlar else 0.0)


def _acikla(raw):
    hata = raw.lower()
    if "private video" in hata or "members-only" in hata or "sign in" in hata or "age-restricted" in hata:
        return "YouTube giriş veya erişim izni istiyor. Neon tarayıcı çerezlerinizi kullanmaz. Erişebildiğiniz yerel dosyayı seçin."
    if "429" in hata:
        return "YouTube geçici istek sınırı bildirdi (429). Bir süre sonra tekrar deneyin."
    if "403" in hata:
        return "YouTube medyaya erişimi reddetti (403). yt-dlp sürümünü denetleyin veya yerel dosyayı seçin."
    if "format is not available" in hata or "no video formats" in hata:
        return "Uygun YouTube medya akışı bulunamadı. yt-dlp sürümünü ve Node.js kurulumunu denetleyin."
    if "unavailable" in hata or "removed" in hata:
        return "Bu YouTube videosu kullanılamıyor. Bağlantıyı ve erişimini denetleyin."
    return "YouTube medyası alınamadı. Ağ bağlantısını, videonun erişimini ve yt-dlp sürümünü denetleyin."


def _sn(saniye):
    return f"{saniye:.3f}".rstrip("0").rstrip(".")


class YouTube:
    def __init__(self, bag, yt, ffmpeg, node, ortam):
        if not yt:
            raise BaglantiHatasi("YouTube için yt-dlp gerekli. Neon kurulumunu -YouTube seçeneğiyle çalıştırın.")
        self.bag = bag
        self.ortam = {k: v for k, v in ortam.items() if k.upper() not in
                      {"NODE_OPTIONS", "NODE_PATH", "FFREPORT", "PYTHONPATH", "PYTHONHOME"}}
        self.komut = [yt, "--ignore-config", "--no-plugin-dirs", "--no-cache-dir", "--no-playlist",
                      "--no-remote-components", "--no-js-runtimes", "--no-color", "--no-progress",
                      "--no-warnings", "--no-mtime", "--socket-timeout", "15", "--retries", "1",
                      "--extractor-retries", "1", "--abort-on-unavailable-fragments",
                      "--ffmpeg-location", str(Path(ffmpeg).parent)]
        if node:
            self.komut += ["--js-runtimes", "node:" + node]

    def _calistir(self, dizin, secenekler, sure):
        komut = self.komut + secenekler + ["--", self.bag.url]
        try:
            sonuc = subprocess.run(komut, cwd=dizin, capture_output=True, encoding="utf-8", errors="replace",
                                   stdin=subprocess.DEVNULL, timeout=sure, env=self.ortam, check=False)
        except subprocess.TimeoutExpired:
            raise BaglantiHatasi("YouTube yanıtı zaman aşımına uğradı. Daha kısa bir aralıkla tekrar deneyin.") from None
        except OSError:
            raise BaglantiHatasi("yt-dlp başlatılamadı. Kurulumu denetleyin.") from None
        if sonuc.returncode:
            raise BaglantiHatasi(_acikla(sonuc.stderr))
        return sonuc.stdout.strip()

    def sure_ogren(self):
        with tempfile.TemporaryDirectory(prefix="Neon-YT-bilgi-") as dizin:
            satir = self._calistir(dizin, ["--simulate", "--print", _BILGI], 75)
        try:
            bilgi = json.loads(satir)
            if not isinstance(bilgi, dict) or bilgi.get("id") != self.bag.kimlik:
                raise ValueError
            if bilgi.get("live_status") not in ("not_live", "was_live"):
                raise BaglantiHatasi("Canlı veya henüz başlamamış yayınlar desteklenmiyor. Tamamlanmış bir video seçin.")
            if bilgi.get("availability") not in ("public", "unlisted") or float(bilgi.get("age_limit") or 0) >= 18:
                raise BaglantiHatasi("Video herkese açık değil veya yaş kısıtlı. Neon giriş bilgilerini kullanmaz.")
            sure = float(bilgi["duration"])
            if not math.isfinite(sure) or sure <= 0:
                raise ValueError
            return sure
        except (KeyError, ValueError, TypeError, OverflowError):
            raise BaglantiHatasi("YouTube video kimliği veya süresi doğrulanamadı.") from None

    def indir(self, dizin, bas, son, tur):
        """One freshly created directory, fixed basename, no remote text in filenames."""
        bicim = {"video": _VIDEO, "ses": _SES, "kare": _KARE}[tur]
        secenekler = ["--no-simulate", "--format", bicim, "--merge-output-format", "mp4",
                      "--match-filter", "!is_live & !is_upcoming", "--download-sections",
                      "*" + _sn(bas) + "-" + _sn(son), "--force-keyframes-at-cuts",
                      "--output", "kaynak.%(ext)s", "--print", "before_dl:%(id)s"]
        kimlik = self._calistir(dizin, secenekler, 120 + int(son - bas) * 2)
        for uzanti in ((".m4a", ".mp4") if tur == "ses" else (".mp4",)):
            kaynak = Path(dizin) / ("kaynak" + uzanti)
            if (kimlik == self.bag.kimlik and not kaynak.is_symlink() and kaynak.is_file()
                    and 0 < kaynak.stat().st_size <= 400 * 1024**2):
                return kaynak
        raise BaglantiHatasi("YouTube'dan beklenen ses veya görüntü alınamadı. Daha kısa bir aralık deneyin.")
