"""Neon for Antigravity App. Python 3.11+, JSON-RPC over stdio, no listening port."""
from __future__ import annotations

import hashlib
import json
import os
import re
import secrets
import subprocess
import sys
import tempfile
import threading
import time
from concurrent.futures import ThreadPoolExecutor
from pathlib import Path
from urllib.parse import urlsplit

ROOT = Path(__file__).resolve().parent
UI = "ui://neon/panel.html"
MIME = "text/html;profile=mcp-app"
AG_UI = "com.google.antigravity/ui"
MCP_UI = "io.modelcontextprotocol/ui"
MODEL = "gemini-4-neon-high"
VERSION = "5.0.0"
MODEL_RE = re.compile(r"^gemini-[a-z0-9.-]{1,80}$")
TASK_ID_RE = re.compile(r"^[0-9]{8}-[0-9]{6}-[0-9a-f]{10}$")
MAX_BYTES = 1024 * 1024
MAX_ANSWER = 64000
MEDIA = {".mp4", ".mov", ".webm", ".mkv", ".wav", ".mp3", ".m4a", ".ogg", ".flac", ".aac", ".avi"}
HOSTS = {"youtube.com", "www.youtube.com", "youtu.be", "www.youtu.be", "m.youtube.com",
         "music.youtube.com", "youtube-nocookie.com", "www.youtube-nocookie.com"}


QUEUE_PAGE_SIZE = 8


class ToolError(Exception):
    """A message safe for the App, without arbitrary child process logs."""


class RpcError(Exception):
    def __init__(self, code, message):
        self.code, self.message = code, message


def app_host(params):
    ext = params.get("capabilities", {}).get("extensions", {})
    ag = ext.get(AG_UI)
    return (not os.environ.get("NEON_APP_CHILD") and isinstance(ext.get(MCP_UI), dict)
            and isinstance(ag, dict) and any(k in ag.get("entrypoints", []) for k in ("global", "aux_pane")))


def tool(name, title, description, properties=None, required=(), *, widget=False, private=False, readonly=False):
    schema = {"type": "object", "properties": properties or {}, "additionalProperties": False}
    if required:
        schema["required"] = list(required)
    t = dict(name=name, title=title, description=description, inputSchema=schema,
             annotations=dict(title=title, readOnlyHint=readonly, destructiveHint=False,
                              idempotentHint=readonly, openWorldHint=not widget))
    if widget:
        t["_meta"] = {"ui": {"resourceUri": UI}, AG_UI: {"entrypoints": [
            {"type": kind, "title": "Neon"} for kind in ("global", "aux_pane")]}}
    elif private:
        t["_meta"] = {"ui": {"visibility": ["app"]}}
    return t


media_fields = {
    "source": {"type": "string", "maxLength": 4096, "minLength": 1},
    "question": {"type": "string", "maxLength": 3000},
    "mode": {"type": "string", "enum": ["sor", "izle", "dinle"]},
    "start": {"type": "integer", "minimum": 0, "maximum": 86400},
    "duration": {"type": "integer", "minimum": 1, "maximum": 86400},
    "send": {"type": "boolean", "description": "Only true when the user requests analysis via Neon/Google. False only plans."},
}
TOOLS = [
    tool("neon_merkez", "Neon", "Open Neon inside Antigravity App. Neon panelini aç, hesapları yönet, "
         "Neon sohbeti başlat veya yerel bir medya dosyası seç.", widget=True, readonly=True),
    tool("neon_durum", "Neon kotaları", "Check current Neon slot, automatic switching and remaining quotas of "
         "the three Neon profiles. Does not change Antigravity App sign-in.", readonly=True),
    tool("neon_sohbet", "Neon’a sor", "When explicitly asked to ask Neon, send a self-contained text question to "
         "Neon's three-profile Gemini pool. No project access. Never forward secrets or unrelated chat history. "
         "Use session only for a follow-up in this conversation.",
         {"message": {"type": "string", "minLength": 1, "maxLength": 5500},
          "session": {"type": "string", "pattern": "^[0-9a-f]{32}$"}}, ("message",)),
    tool("neon_youtube", "Neon ile YouTube incele", "Analyze a user-provided public YouTube URL via Neon. "
         "Use send=false to plan, send=true for requested analysis via Google. Times in seconds. "
         "Default is a 25-second excerpt. For the entire video plan first and set duration to the full length. "
         "Only report verified findings for the interval returned.", media_fields, ("source", "send")),
    tool("neon_medya", "Neon medya", "Analyze the user's chosen local recording or YouTube link.",
         media_fields, ("source", "send"), private=True),
    tool("neon_kuyruk", "Neon görev kuyruğu", "Inspect, add, edit, or reorder tasks in an MCP-enabled Git project's Neon queue.",
         {"project": {"type": "string", "minLength": 3, "maxLength": 1024},
          "action": {"type": "string", "enum": ["status", "add", "move", "edit"]},
          "id": {"type": "string", "pattern": "^[0-9]{8}-[0-9]{6}-[0-9a-f]{10}$"},
          "direction": {"type": "string", "enum": ["one", "sonraya", "basa", "sona"]},
          "page": {"type": "integer", "minimum": 1, "maximum": 150},
          "task": {"type": "string", "minLength": 1, "maxLength": 6000},
          "agents": {"type": "integer", "minimum": 0, "maximum": 3},
          "branch": {"type": "boolean"}},
         ("project", "action"), private=True),
    tool("neon_panel", "Hesapları yönet", "Open the installed Neon desktop account manager.", private=True),
]
BY_NAME = {t["name"]: t for t in TOOLS}


def checked(name, args):
    if name not in BY_NAME or not isinstance(args, dict):
        raise RpcError(-32602, "Bilinmeyen araç veya geçersiz argüman.")
    schema = BY_NAME[name]["inputSchema"]
    fields = schema["properties"]
    if set(args) - set(fields) or set(schema.get("required", [])) - set(args):
        raise ToolError("Eksik veya desteklenmeyen alan.")
    for key, value in args.items():
        s = fields[key]
        if s["type"] == "string":
            if (not isinstance(value, str) or "\0" in value or len(value) > s.get("maxLength", 5500)
                    or len(value.strip()) < s.get("minLength", 0)
                    or ("pattern" in s and not re.fullmatch(s["pattern"], value))
                    or ("enum" in s and value not in s["enum"])):
                raise ToolError("Geçersiz metin alanı.")
        elif s["type"] == "integer":
            if type(value) is not int or not s["minimum"] <= value <= s["maximum"]:
                raise ToolError("Geçersiz sayı." if key in ("page", "agents") else "Geçersiz zaman aralığı.")
        elif type(value) is not bool:
            raise ToolError("Gönderme tercihi açıkça belirtilmeli.")


def project_dir(raw):
    s = raw.strip()
    if any(ord(c) < 32 for c in s) or not re.match(r"^[a-zA-Z]:[\\/]", s) or ":" in s[2:]:
        raise ToolError("Geçerli bir yerel Git projesi klasörü girin.")
    path = Path(s)
    if ".." in path.parts or any(p.casefold() in {".gemini", ".claude", ".ssh", ".git", "neonagy"} for p in path.parts):
        raise ToolError("Geçerli bir yerel Git projesi klasörü girin.")
    if not path.is_dir() or path.resolve() != path:
        raise ToolError("Proje klasörü bulunamadı veya başka konuma yönlendiriliyor.")
    return str(path)


def media_args(name, args):
    source = args["source"].strip()
    if any(ord(c) < 32 for c in source):
        raise ToolError("Geçersiz kaynak.")
    if source.split("/", 1)[0].lower() in HOSTS:
        source = "https://" + source
    link = source.lower().startswith(("http://", "https://"))
    if link:
        try:
            valid = urlsplit(source).netloc.lower() in HOSTS and "\\" not in source
        except ValueError:
            valid = False
        if not valid:
            raise ToolError("Tek bir YouTube bağlantısı kullanın.")
    else:
        if name != "neon_medya":
            raise ToolError("Yerel dosyaları Neon panelinden seçin.")
        path = Path(source)
        if (not re.match(r"^[a-zA-Z]:[\\/]", source) or ":" in source[2:] or ".." in path.parts
                or path.suffix.lower() not in MEDIA or {"start", "duration"} & args.keys()
                or any(p.casefold() in {".gemini", ".claude", ".ssh", ".git", "neonagy"} for p in path.parts)):
            raise ToolError("Desteklenen yerel bir ses veya video dosyasının tam yolunu girin.")
        if not path.is_file() or path.resolve() != path:
            raise ToolError("Dosya bulunamadı veya başka konuma yönlendiriliyor.")
    mode = args.get("mode", "sor")
    question = args.get("question", "").strip() or (
        "Konuşmayı ve duyulan sesleri kısaca özetle." if mode == "dinle"
        else "Görüntü ve ses bulgularını ayrı ayrı kısaca özetle.")
    cmd = ["kulak-goz", mode, "--json", "--gonder" if args["send"] else "--kuru"]
    if link:
        if "start" in args:
            cmd += ["--baslangic", str(args["start"])]
        if name == "neon_youtube" or "duration" in args:
            cmd += ["--sure", str(args.get("duration", 25))]
    if mode != "sor":
        cmd += ["--soru=" + question]
    cmd += ["--", source]
    if mode == "sor":
        cmd.append(question)
    return cmd


def status_data(raw, busy, model=MODEL):
    accounts = []
    for acc in raw["accounts"]:
        def fmt(key):
            s = str(acc.get(key, "")).strip()
            if s in ("<%1", "<1%"):
                return "<1%"
            m = re.fullmatch(r"%?(\d{1,3})%?", s)
            return m[1] + "%" if m and int(m[1]) <= 100 else "—"
        accounts.append(dict(slot=acc["Slot"], ready=acc["Ready"], empty=acc["Empty"],
                             short=fmt("Short"), weekly=fmt("Weekly")))
    resolved = raw.get("resolved_model")
    if not (isinstance(resolved, str) and MODEL_RE.fullmatch(resolved)):
        resolved = model
    return dict(accounts=accounts, active=raw["active"], automatic=raw["automatic"],
                ready=bool(raw["ready"]), busy=busy, model=resolved)


def media_result(data, sent):
    plan = data.get("durum") == "plan"
    if (not sent and not plan) or (sent and (data.get("durum") != "tamam" or data.get("okundu") is not True)):
        raise ToolError("İncelemenin tamamı doğrulanamadı. Tamamlanan bölümler korunur.")
    parts = data.get("dilimler", [])
    slots = list(dict.fromkeys(p["hesap"] for p in parts if p.get("hesap") in (1, 2, 3)))
    answer = data.get("yanit") or ""
    if not answer and sent:
        answer = "\n".join(f"{b.get('an') or ''} {b.get('not') or ''}" for b in data.get("bulgular", []))
    result = dict(plan=plan, verified=sent and not plan, start=data.get("baslangic", 0),
                  end=data.get("bitis", data.get("sure")), total=data.get("toplam", data.get("sure")),
                  requests=data.get("istek_sayisi", len(parts) or 1), answer=answer[:MAX_ANSWER])
    if data.get("hesap") or slots:
        result["slot"] = data.get("hesap") or slots[-1]
        result["slots"] = slots or [result["slot"]]
    if data.get("rapor"):
        result["report"] = data["rapor"]
    return result


def failure(text):
    error = text.lower()
    if "neon proje mcp ac" in error:
        return "Bu klasörde önce 'neon proje mcp ac' çalıştırın veya Neon panelinden MCP erişimini açın."
    if "git projesi" in error or "git kökü" in error or "proje kökü değişti" in error:
        return "Geçerli bir yerel Git projesi seçin."
    if "otomasyon kapalı" in error:
        return "Bu projede otomasyon kapalı."
    if "hesap işlemi" in error:
        return "Bir hesap işlemi sürüyor. İşlem bitince tekrar deneyin."
    if "oturumu açık" in error or "oturumu a" in error:
        return "Başka bir Neon oturumu açık. Bitmesini bekleyip tekrar deneyin."
    if "kota" in error:
        return "Kullanılabilir kota bulunamadı. Hesapları ve otomatik geçişi kontrol edin."
    if "youtube" in error or "yt-dlp" in error or "aralık geçersiz" in error:
        # Only fixed, safe diagnostics. Never echo an arbitrary URL, path or model response.
        if "aralık geçersiz" in error:
            return "İstenen süre videoyu aşıyor. Daha kısa bir aralık seçin."
        return "YouTube kesiti alınamadı. Erişimi, süreyi ve Neon YouTube kurulumunu kontrol edin."
    if "95 mb" in error or "uzantı" in error:
        return "Dosyayı İzle veya Dinle ile bölümler halinde inceleyin."
    if "konuşma" in error:
        return "Neon konuşması sürdürülemedi. Yeni sohbet başlatın."
    return "İşlem tamamlanmadı. Neon hesaplarını ve medya araçlarını kontrol edin."


class Neon:
    def __init__(self):
        self.exe = Path(os.environ.get("NEON_APP_EXE") or Path.home() / ".local/bin/neon.exe")
        self.env = dict(os.environ, NEON_APP_CHILD="1", NEON_KG_EXE=str(self.exe),
                        PYTHONUTF8="1", PYTHONDONTWRITEBYTECODE="1", AGY_CLI_DISABLE_AUTO_UPDATE="true")
        self.lock = threading.Lock()
        self.sessions = {}
        self.last_status = None
        self.status_lock = threading.Lock()
        self.resolved_model = None

    def run(self, argv, cwd, timeout, payload=None):
        if not self.exe.is_absolute() or not self.exe.is_file() or self.exe.name.lower() != "neon.exe":
            raise ToolError("Neon kurulamadı veya neon.exe bulunamadı.")
        try:
            p = subprocess.run([str(self.exe), *argv], cwd=cwd, env=self.env,
                               input=payload if payload is not None else "", capture_output=True,
                               encoding="utf-8", errors="replace", timeout=timeout, check=False,
                               creationflags=getattr(subprocess, "CREATE_NO_WINDOW", 0))
        except subprocess.TimeoutExpired:
            raise ToolError("Neon zaman aşımına uğradı. İşlemi yinelemeden önce durumunu kontrol edin.") from None
        if p.returncode != 0:
            raise ToolError(failure(p.stderr))
        return p.stdout.strip(), p.stderr

    def status(self):
        with self.status_lock:
            if self.last_status and time.monotonic() - self.last_status[0] < 5:
                return self.last_status[1]
            text, _ = self.run(["_kg", "kontrol"], ROOT, 105, json.dumps({"model": "auto"}))
            raw = json.loads(text)
            resolved = raw.get("resolved_model")
            if isinstance(resolved, str) and MODEL_RE.fullmatch(resolved):
                self.resolved_model = resolved
            indicator, _ = self.run(["simge", "durum"], ROOT, 10)
            result = status_data(raw, "oturumu çalışıyor" in indicator or self.lock.locked(), self.resolved_model or MODEL)
            self.last_status = time.monotonic(), result
            return result

    def mcp_batch(self, calls):
        msgs = [
            {"jsonrpc": "2.0", "id": 1, "method": "initialize", "params": {"protocolVersion": "2025-06-18"}},
            {"jsonrpc": "2.0", "method": "notifications/initialized"},
        ]
        for idx, (tool_name, tool_args) in enumerate(calls, start=2):
            msgs.append({"jsonrpc": "2.0", "id": idx, "method": "tools/call",
                         "params": {"name": tool_name, "arguments": tool_args}})
        payload = "\n".join(json.dumps(m, ensure_ascii=False) for m in msgs) + "\n"
        out, _ = self.run(["mcp"], ROOT, 30, payload)
        by_id = {}
        for line in out.splitlines():
            try:
                pkt = json.loads(line)
                if isinstance(pkt, dict) and pkt.get("id") is not None:
                    by_id[pkt["id"]] = pkt
            except ValueError:
                continue
        results = []
        for idx in range(2, 2 + len(calls)):
            pkt = by_id.get(idx)
            if not pkt or "error" in pkt:
                raise ToolError("Neon MCP yanıt vermedi.")
            res = pkt.get("result") or {}
            text = "\n".join(c.get("text", "") for c in res.get("content", []) if c.get("type") == "text")
            if res.get("isError"):
                raise ToolError(failure(text))
            results.append(text)
        return results

    def queue(self, args):
        project = project_dir(args["project"])
        action = args["action"]
        if action == "add":
            task = args.get("task", "").strip()
            if not task:
                raise ToolError("Görev metni gerekli.")
            payload = {"project": project, "task": task, "agents": args.get("agents", 0)}
            if args.get("branch"):
                payload["branch"] = True
            [text] = self.mcp_batch([("neon_queue", payload)])
            task_id = text.split("•")[-1].strip() if "•" in text else ""
            return {"project": project, "id": task_id, "message": text}
        if action == "move":
            tid = args.get("id", "")
            direction = args.get("direction", "")
            if not tid or not direction:
                raise ToolError("Görev kimliği ve taşıma yönü gerekli.")
            [text] = self.mcp_batch([("neon_queue_move", {"project": project, "id": tid, "direction": direction})])
            return {"project": project, "id": tid, "message": text}
        if action == "edit":
            tid = args.get("id", "")
            task = args.get("task", "").strip()
            if not tid or not task:
                raise ToolError("Görev kimliği ve yeni görev metni gerekli.")
            payload = {"project": project, "id": tid, "task": task}
            if "agents" in args:
                payload["agents"] = args["agents"]
            [text] = self.mcp_batch([("neon_queue_edit", payload)])
            return {"project": project, "id": tid, "message": text}
        [listing] = self.mcp_batch([("neon_status", {"project": project})])
        queued, recent = [], []
        phases = {}
        changed = "Kuyruk değişti veya okunamadı. Durumu gör ile yenileyin."
        if listing.strip() != "Görev yok":
            for line in listing.splitlines():
                if not line.strip():
                    continue
                head, _, phase = line.partition("•")
                tid, phase = head.strip(), phase.strip()
                if not TASK_ID_RE.fullmatch(tid) or not phase or tid in phases:
                    raise ToolError(changed)
                phases[tid] = phase
                (queued if phase == "sırada" else recent).append(tid)
        # Keep execution order for pending work. Fetch details only for the
        # visible page, including the job just moved across a page boundary.
        ids = queued + list(reversed(recent))
        pages = max(1, (len(ids) + QUEUE_PAGE_SIZE - 1) // QUEUE_PAGE_SIZE)
        page = min(args.get("page", 1), pages)
        selected = args.get("id")
        if selected in phases:
            page = ids.index(selected) // QUEUE_PAGE_SIZE + 1
        start = (page - 1) * QUEUE_PAGE_SIZE
        visible = ids[start:start + QUEUE_PAGE_SIZE]
        details = []
        if visible:
            raw = self.mcp_batch([("neon_task_detail", {"project": project, "id": tid}) for tid in visible])
            if len(raw) != len(visible):
                raise ToolError(changed)
            for position, (tid, text) in enumerate(zip(visible, raw), start=start + 1):
                try:
                    item = json.loads(text)
                except ValueError:
                    raise ToolError(changed) from None
                if not isinstance(item, dict) or item.get("id") != tid or item.get("phase") != phases[tid]:
                    raise ToolError(changed)
                if phases[tid] == "sırada":
                    item["position"] = position
                details.append(item)
        return {"project": project, "tasks": details, "page": page, "pages": pages, "total": len(ids)}

    def release(self, key):
        tmp = self.sessions.pop(key)
        # Neon bookmarks are per working directory. Remove only this private folder's bookmark.
        digest = hashlib.sha256(str(Path(tmp.name)).lower().encode("utf8")).hexdigest()
        local = Path(os.environ.get("LOCALAPPDATA", ""))
        if local.is_absolute():
            (local / "NeonAgy" / "sessions" / (digest + ".json")).unlink(missing_ok=True)
        tmp.cleanup()

    def chat(self, args):
        key = args.get("session")
        if key is not None and key not in self.sessions:
            raise ToolError("Neon oturumunun süresi doldu. Yeni sohbet başlatın.")
        new = key is None
        if new:
            if len(self.sessions) >= 16:
                self.release(next(iter(self.sessions)))
            key = secrets.token_hex(16)
            self.sessions[key] = tempfile.TemporaryDirectory(prefix="Neon-App-", ignore_cleanup_errors=True)
        try:
            prompt = ("Answer the user directly in their language using only this conversation. "
                      "Do not call tools, browse, access files, run commands, or delegate. "
                      "If project context is missing, ask for it.\n\n" + args["message"].strip())
            argv = ([] if new else ["devam"]) + ["--mode", "plan", "--sandbox", "--disable-slash-commands",
                                                 "--model", self.resolved_model or "auto", "-p", prompt]
            answer, log = self.run(argv, self.sessions[key].name, 1200)
            matches = re.findall(r"Neon\s*•\s*Hesap ([123])/3", log)
            if not answer or not matches or "↳" in log:
                raise ToolError("Neon yanıtı doğrulanamadı. Sohbet yalnız metin sorularını destekler.")
            return dict(answer=answer[:MAX_ANSWER], slot=int(matches[-1]), session=key)
        except Exception:
            if new:
                self.release(key)
            raise

    def call(self, name, args):
        checked(name, args)
        if name == "neon_merkez":
            return {"refresh": True}
        if name == "neon_durum":
            return self.status()
        if name == "neon_kuyruk":
            return self.queue(args)
        if name == "neon_panel":
            self.run(["panel"], ROOT, 20)
            return {"message": "Neon Hesap Merkezi açıldı."}
        if not self.lock.acquire(blocking=False):
            raise ToolError("Neon başka bir istek üzerinde çalışıyor. Bitmesini bekleyin.")
        try:
            if name == "neon_sohbet":
                return self.chat(args)
            argv = media_args(name, args)
            raw, _ = self.run(argv, ROOT, 1740)
            return media_result(json.loads(raw), args["send"])
        finally:
            self.last_status = None
            self.lock.release()

    def close(self):
        for key in list(self.sessions):
            self.release(key)


def result_content(value):
    return {"content": [{"type": "text", "text": json.dumps(value, ensure_ascii=False)}],
            "structuredContent": value}


class Server:
    def __init__(self):
        self.enabled = self.initialized = False
        self.neon = Neon()
        self.output_lock = threading.Lock()
        self.pending = {}

    def handle(self, method, params):
        if method == "initialize":
            if self.initialized:
                raise RpcError(-32600, "MCP already initialized")
            self.enabled = app_host(params)
            self.initialized = True
            requested = params.get("protocolVersion")
            version = requested if requested in ("2024-11-05", "2025-03-26", "2025-06-18", "2025-11-25") else "2025-11-25"
            return dict(protocolVersion=version, serverInfo=dict(name="neon", version=VERSION),
                        capabilities={"tools": {}, "resources": {}} if self.enabled else {})
        if method == "ping":
            return {}
        if not self.initialized:
            raise RpcError(-32600, "Initialize first")
        if method == "tools/list":
            return {"tools": TOOLS if self.enabled else []}
        if method == "resources/list":
            return {"resources": [dict(uri=UI, name="Neon", mimeType=MIME)] if self.enabled else []}
        if method == "resources/templates/list":
            return {"resourceTemplates": []}
        if self.enabled and method == "resources/read" and params.get("uri") == UI:
            return {"contents": [dict(uri=UI, mimeType=MIME, text=(ROOT / "panel.html").read_text("utf8"),
                                      _meta={"ui": {"prefersBorder": False}})]}
        if self.enabled and method == "tools/call":
            return result_content(self.neon.call(params.get("name"), params.get("arguments", {})))
        raise RpcError(-32601, "Unavailable outside the Neon App interface or invalid request")

    def respond(self, packet):
        ident = packet.get("id")
        try:
            result = self.handle(packet["method"], packet.get("params", {}))
            msg = {"result": result}
        except RpcError as exc:
            msg = {"error": dict(code=exc.code, message=exc.message)}
        except ToolError as exc:
            msg = {"result": {"isError": True, "content": [dict(type="text", text=str(exc))]}}
        except Exception:
            msg = {"error": dict(code=-32603, message="Neon isteği işlenemedi.")}
        with self.output_lock:
            if packet["method"] == "tools/call":
                stop = self.pending.pop(ident, None)
                if stop is not None and stop.is_set():
                    return
            print(json.dumps(dict(jsonrpc="2.0", id=ident, **msg), ensure_ascii=False), flush=True)

    def serve(self):
        try:
            with ThreadPoolExecutor(max_workers=4) as pool:
                for line in sys.stdin.buffer:
                    if len(line) > MAX_BYTES:
                        continue
                    try:
                        packet = json.loads(line)
                    except (ValueError, UnicodeError):
                        continue
                    if not isinstance(packet, dict) or packet.get("jsonrpc") != "2.0":
                        continue
                    if packet.get("method") == "notifications/cancelled":
                        with self.output_lock:
                            stop = self.pending.get(packet.get("params", {}).get("requestId"))
                            if stop:
                                stop.set()
                        continue
                    if type(packet.get("id")) not in (str, int) or not isinstance(packet.get("method"), str):
                        continue
                    if self.enabled and packet["method"] == "tools/call":
                        with self.output_lock:
                            if packet["id"] in self.pending or len(self.pending) >= 4:
                                print(json.dumps(dict(jsonrpc="2.0", id=packet["id"],
                                                      error=dict(code=-32600, message="Neon meşgul."))), flush=True)
                                continue
                            self.pending[packet["id"]] = threading.Event()
                        pool.submit(self.respond, packet)
                    else:
                        self.respond(packet)
        finally:
            self.neon.close()


if __name__ == "__main__":
    sys.stdout.reconfigure(encoding="utf-8", errors="replace", newline="\n")
    Server().serve()
