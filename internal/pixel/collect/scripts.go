package collect

// The v1 mail-host scripts (integrations/email_read.py _LIST_SCRIPT/
// _READ_SCRIPT), ported VERBATIM — the SSH leg pipes the identical python
// to the mail host (R10-c1); generated from the running v1 module.

const listScript = `import imaplib, email, json, os
from email.header import decode_header

def decode_str(s):
    if s is None:
        return ""
    parts = decode_header(s)
    result = []
    for part, enc in parts:
        if isinstance(part, bytes):
            result.append(part.decode(enc or "utf-8", errors="replace"))
        else:
            result.append(part)
    return "".join(result)

try:
    m = imaplib.IMAP4_SSL(os.environ["IMAP_HOST"], int(os.environ["IMAP_PORT"]), timeout=15)
    m.login(os.environ["EMAIL_USER"], os.environ["EMAIL_PASS"])
    m.select('"INBOX"', readonly=True)
    status, data = m.search(None, "ALL")
    if status != "OK":
        print(json.dumps({"error": "search failed"}))
        raise SystemExit
    ids = data[0].split()
    ids.reverse()
    ids = ids[: int(os.environ["LIMIT"])]
    emails = []
    for mid in ids:
        status, msg_data = m.fetch(mid, "(BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)] FLAGS)")
        if status != "OK":
            continue
        raw = msg_data[0][1] if msg_data and msg_data[0] else b""
        msg = email.message_from_bytes(raw)
        flags = ""
        if msg_data and msg_data[0] and isinstance(msg_data[0], tuple):
            flags = str(msg_data[0][0])
        emails.append({
            "id": mid.decode(),
            "from": decode_str(msg.get("From", "")),
            "subject": decode_str(msg.get("Subject", "")),
            "date": msg.get("Date", ""),
            "seen": "\\Seen" in flags,
        })
    m.logout()
    result = {
        "emails": emails, "folder": "INBOX", "count": len(emails),
        "account": os.environ["EMAIL_USER"],
    }
    print(json.dumps(result))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`

// archiveScript (2.2.9): mark seen / move / copy messages. Write legs ride
// SELECT (read-write) + STORE / MOVE / COPY — the v1 read-only legs are
// untouched. MODE: markread|markunread|move|copy; FOLDER = target mailbox
// ("" for flag-only ops). MAILBOX defaults to INBOX.
const archiveScript = `import imaplib, email, json, os

def _pick(mail, pat):
    folders = [f.decode() if isinstance(f, bytes) else f for f in mail.list()[1]]
    for f in folders:
        name = f.rsplit('"/"', 1)[-1].strip('"')
        if name.lower() == pat.lower():
            return name
    return None

try:
    m = imaplib.IMAP4_SSL(os.environ["IMAP_HOST"], int(os.environ["IMAP_PORT"]), timeout=15)
    m.login(os.environ["EMAIL_USER"], os.environ["EMAIL_PASS"])
    mode = os.environ["MODE"]
    src = os.environ.get("MAILBOX", "INBOX") or "INBOX"
    src_name = _pick(m, src) or src
    typ, _ = m.select(src_name, readonly=False)
    if typ != "OK":
        print(json.dumps({"error": "cannot open mailbox: " + src_name}))
        raise SystemExit
    out = {"mode": mode, "mailbox": src_name, "applied": []}
    ids = [i for i in os.environ["MESSAGE_IDS"].split(",") if i.strip()]
    if mode in ("markread", "markunread"):
        flags = "(\\Seen)" if mode == "markread" else "(\\Seen)"
        op = "+FLAGS.SILENT" if mode == "markread" else "-FLAGS.SILENT"
        for mid in ids:
            t, d = m.store(mid, op, flags)
            out["applied"].append({"id": mid, "ok": t == "OK"})
    elif mode in ("move", "copy"):
        dst = os.environ.get("FOLDER", "")
        dst_name = _pick(m, dst)
        if dst_name is None:
            m.create(dst)
            dst_name = dst
        for mid in ids:
            if mode == "copy":
                t, d = m.copy(mid, dst_name)
                out["applied"].append({"id": mid, "ok": t == "OK"})
            else:
                t, d = m._simple_command("UID MOVE" if False else "MOVE", mid, dst_name)
                if t != "OK":
                    # RFC 6851 MOVE unsupported: fallback COPY+STORE \Deleted+EXPUNGE
                    t2, _ = m.copy(mid, dst_name)
                    ok2 = t2 == "OK"
                    t3, _ = m.store(mid, "+FLAGS.SILENT", "(\\Deleted)")
                    t4, _ = m.expunge()
                    out["applied"].append({"id": mid, "ok": ok2 and t3 == "OK", "fallback": True})
                else:
                    out["applied"].append({"id": mid, "ok": True})
        if mode == "move":
            try:
                t, _ = m.expunge()
            except Exception:
                pass
    elif mode == "delete":
        for mid in ids:
            t, _ = m.store(mid, "+FLAGS.SILENT", "(\\Deleted)")
            out["applied"].append({"id": mid, "ok": t == "OK"})
        m.expunge()
    else:
        print(json.dumps({"error": "unsupported mode: " + mode}))
        raise SystemExit
    m.logout()
    print(json.dumps({"archived": out, "account": os.environ["EMAIL_USER"]}))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`

// classifyScript (2.2.9): read-only header census over ALL mailboxes, scored
// by caller policy (work/life keywords) - returns per-folder counts so the
// office can propose sorts without touching mail.
const classifyScript = `import imaplib, email, json, os, re
from email.header import decode_header

def decode_str(s):
    if s is None:
        return ""
    parts = decode_header(s)
    result = []
    for part, enc in parts:
        if isinstance(part, bytes):
            result.append(part.decode(enc or "utf-8", errors="replace"))
        else:
            result.append(part)
    return "".join(result)

RULES = json.loads(os.environ.get("RULES", "{}"))
try:
    m = imaplib.IMAP4_SSL(os.environ["IMAP_HOST"], int(os.environ["IMAP_PORT"]), timeout=15)
    m.login(os.environ["EMAIL_USER"], os.environ["EMAIL_PASS"])
    boxes = [f.decode() if isinstance(f, bytes) else f for f in m.list()[1]]
    per_folder = {}
    matches = []
    for fdesc in boxes:
        name = fdesc.rsplit('"/"', 1)[-1].strip('"')
        if not name or name in ("Trash", "Junk", "Drafts"):
            continue
        typ, _ = m.select(name, readonly=True)
        if typ != "OK":
            continue
        status, data = m.search(None, "ALL")
        if status != "OK":
            continue
        ids = data[0].split()
        ids.reverse()
        ids = ids[: int(os.environ.get("LIMIT", "200"))]
        counts = {"n": len(ids), "buckets": {}}
        for mid in ids:
            t, md = m.fetch(mid, "(BODY.PEEK[HEADER.FIELDS (FROM SUBJECT)])")
            if t != "OK" or not md or not md[0]:
                continue
            raw = md[0][1] if isinstance(md[0], tuple) else b""
            msg = email.message_from_bytes(raw)
            subject = decode_str(msg.get("Subject", ""))
            frm = decode_str(msg.get("From", ""))
            blob = (subject + " " + frm).lower()
            hit = None
            for bucket, kws in RULES.items():
                if any(k.lower() in blob for k in kws):
                    hit = bucket
                    break
            if hit:
                counts["buckets"][hit] = counts["buckets"].get(hit, 0) + 1
                matches.append({"id": mid.decode(), "folder": name, "bucket": hit,
                                "subject": subject[:80]})
        per_folder[name] = counts
    m.logout()
    print(json.dumps({"account": os.environ["EMAIL_USER"], "folders": per_folder,
                      "matches": matches[: int(os.environ.get("MATCH_LIMIT", "20"))]}))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`

const readScript = `import imaplib, email, json, os

try:
    m = imaplib.IMAP4_SSL(os.environ["IMAP_HOST"], int(os.environ["IMAP_PORT"]), timeout=15)
    m.login(os.environ["EMAIL_USER"], os.environ["EMAIL_PASS"])
    m.select('"INBOX"', readonly=True)
    status, msg_data = m.fetch(os.environ["MESSAGE_ID"], "(BODY.PEEK[])")
    if status != "OK":
        print(json.dumps({"error": "fetch failed"}))
        raise SystemExit
    raw = msg_data[0][1] if msg_data and msg_data[0] else b""
    msg = email.message_from_bytes(raw)
    body = ""
    if msg.is_multipart():
        for part in msg.walk():
            if part.get_content_type() == "text/plain" and body == "":
                payload = part.get_payload(decode=True)
                if payload:
                    body = payload.decode("utf-8", errors="replace")
    else:
        payload = msg.get_payload(decode=True)
        if payload:
            body = payload.decode("utf-8", errors="replace")
    m.logout()
    print(json.dumps({
        "id": os.environ["MESSAGE_ID"], "subject": msg.get("Subject", ""),
        "from": msg.get("From", ""), "date": msg.get("Date", ""), "body": body,
    }))
except Exception as e:
    print(json.dumps({"error": str(e)}))
`
