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
