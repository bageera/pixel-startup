package tests

// GO-8 R10 — email check IMAP leg (owner gap-table P1 row 4): the shared
// EmailInboxAdapter seam self-configures the v1 production ladder (direct
// IMAP in-process, else the SSH leg), probe() rides real LOGIN evidence with
// the SSL-always quirk, and the whole leg bundle is DeepEqual to live v1.8.2
// against the same fake mail server.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"app/internal/pixel/collect"
)

const (
	fakeUser = "jake@example.com"
	fakePass = "pass-owner"

	fakeHeader1 = "From: =?utf-8?q?Jon?= <jon@example.com>\r\n" +
		"Subject: =?utf-8?q?Weekly_?=digest\r\n" +
		"Date: Mon, 21 Dec 2026 10:00:00 +0000\r\n"
	fakeHeader2 = "From: daily@example.com\r\n" +
		"Subject: plain subject\r\n" +
		"Date: Mon, 21 Dec 2026 11:00:00 +0000\r\n"
	fakeFullMsg = "From: daily@example.com\r\nTo: jake@example.com\r\n" +
		"Subject: plain subject\r\nDate: Mon, 21 Dec 2026 11:00:00 +0000\r\n" +
		"Content-Type: multipart/mixed; boundary=\"xyz\"\r\n\r\n" +
		"--xyz\r\nContent-Type: application/octet-stream\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\nAAAA\r\n" +
		"--xyz\r\nContent-Type: text/plain\r\n" +
		"Content-Transfer-Encoding: base64\r\n\r\n" +
		"bXVsdGlwYXJ0IGJvZHk=\r\n--xyz--\r\n"
)

// fakeImapServer speaks the subset both stacks exercise: LOGIN, EXAMINE,
// SEARCH ALL, FETCH, LOGOUT (plain IMAP — the batteries set EMAIL_IMAP_TLS=0).
func fakeImapServer(t *testing.T) (addr string, stop func()) {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen: %v", err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			conn, err := l.Accept()
			if err != nil {
				return
			}
			go serveFakeImap(conn)
		}
	}()
	return l.Addr().String(), func() { _ = l.Close() }
}

func serveFakeImap(conn net.Conn) {
	defer conn.Close()
	_, _ = fmt.Fprintf(conn, "* OK [CAPABILITY IMAP4rev1 AUTH=PLAIN] fake-IMAP ready\r\n")
	br := bufio.NewReader(conn)
	for {
		line, err := br.ReadString('\n')
		if err != nil {
			return
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			return
		}
		tag, cmd := fields[0], strings.ToUpper(fields[1])
		rest := ""
		if len(fields) > 2 {
			rest = strings.Join(fields[2:], " ") // no arithmetic slicing: any shape
		}
		switch cmd {
		case "LOGIN":
			_, _ = fmt.Fprintf(conn, "%s OK LOGIN\r\n", tag)
		case "CAPABILITY":
			_, _ = fmt.Fprintf(conn, "* CAPABILITY IMAP4rev1 AUTH=PLAIN\r\n%s OK CAPABILITY completed\r\n", tag)
		case "EXAMINE", "SELECT":
			_, _ = fmt.Fprintf(conn, "* 2 EXISTS\r\n* 0 RECENT\r\n"+
				"%s OK [READ-ONLY] Examine completed\r\n", tag)
		case "SEARCH":
			_, _ = fmt.Fprintf(conn, "* SEARCH 1 2\r\n%s OK Search completed\r\n", tag)
		case "FETCH":
			id, args := "", strings.TrimSpace(rest)
			if i := strings.IndexByte(args, ' '); i >= 0 {
				id, args = args[:i], args[i+1:]
			}
			payload := fakeHeader1
			switch {
			case strings.Contains(args, "BODY.PEEK[]"):
				payload = fakeFullMsg
				_, _ = fmt.Fprintf(conn, "* %s FETCH (FLAGS (\\Seen) BODY[] {%d}\r\n", id, len(payload))
			case id == "1":
				_, _ = fmt.Fprintf(conn, "* 1 FETCH (FLAGS (\\Seen) BODY[HEADER.FIELDS (FROM SUBJECT DATE)] {%d}\r\n", len(payload))
			case id == "2":
				payload = fakeHeader2
				_, _ = fmt.Fprintf(conn, "* 2 FETCH (FLAGS () BODY[HEADER.FIELDS (FROM SUBJECT DATE)] {%d}\r\n", len(payload))
			default:
				_, _ = fmt.Fprintf(conn, "%s OK Fetch completed\r\n", tag)
				continue
			}
			_, _ = conn.Write([]byte(payload))
			// the close paren rides directly after the literal's own CRLF —
			// imaplib reads the trailer line unvalidated (an extra blank line
			// aborts it: "unexpected response: b')'").
			_, _ = fmt.Fprintf(conn, ")\r\n%s OK Fetch completed\r\n", tag)
		case "LOGOUT":
			_, _ = fmt.Fprintf(conn, "* BYE fake-IMAP\r\n%[1]s OK LOGOUT\r\n", tag)
			return
		default:
			_, _ = fmt.Fprintf(conn, "%s BAD unknown %s\r\n", tag, cmd)
		}
	}
}

func emailEnv(t *testing.T, addr string) {
	t.Helper()
	host, port, _ := net.SplitHostPort(addr)
	t.Setenv("EMAIL_IMAP_HOST", host)
	t.Setenv("EMAIL_IMAP_PORT", port)
	t.Setenv("EMAIL_IMAP_TLS", "0") // demo box: plain IMAP for the live leg
	t.Setenv("EMAIL_USER", fakeUser)
	t.Setenv("EMAIL_PASSWORD", fakePass)
}

func resultOf(t *testing.T, out map[string]any) map[string]any {
	t.Helper()
	res, _ := out["result"].(map[string]any)
	if res == nil {
		t.Fatalf("result: %v", out)
	}
	return res
}

// asFloat makes json-numbers comparator-tolerant (float64 after Unmarshal).
func asFloat(v any) float64 {
	f, _ := v.(float64)
	return f
}

func TestEmailCheckLeg(t *testing.T) {
	addr, stop := fakeImapServer(t)
	defer stop()
	emailEnv(t, addr)

	ad := &collect.EmailInboxAdapter{}
	out := ad.Invoke("email.check", map[string]any{"account_id": "owner", "limit": 2})
	if out["transport"] != "imap" || out["supported"] != true {
		t.Fatalf("envelope: %v", out)
	}
	res := resultOf(t, out)
	count := asFloat(res["count"]) // json numbers decode as float64
	if res["folder"] != "INBOX" || count != 2 || res["account"] != fakeUser {
		t.Fatalf("result shape: %v", res)
	}
	emails, _ := res["emails"].([]any)
	if len(emails) != 2 {
		t.Fatalf("emails: %v", emails)
	}
	// v1: list(reversed(SEARCH result)) — the ids arrive newest-first
	first, _ := emails[0].(map[string]any)
	if first["id"] != "2" || first["seen"] != false ||
		first["from"] != "daily@example.com" || first["subject"] != "plain subject" ||
		first["date"] != "Mon, 21 Dec 2026 11:00:00 +0000" {
		t.Fatalf("email 2 first: %v", first)
	}
	second, _ := emails[1].(map[string]any)
	if second["id"] != "1" || second["seen"] != true ||
		second["from"] != "Jon <jon@example.com>" || second["subject"] != "Weekly digest" ||
		second["date"] != "Mon, 21 Dec 2026 10:00:00 +0000" {
		t.Fatalf("email 1 second: %v", second) // reversed, RFC2047 decoded, seen
	}
}

func TestEmailReadLeg(t *testing.T) {
	addr, stop := fakeImapServer(t)
	defer stop()
	emailEnv(t, addr)

	ad := &collect.EmailInboxAdapter{}
	out := ad.Invoke("email.read", map[string]any{"account_id": "owner", "message_id": "3"})
	res := resultOf(t, out)
	if res["id"] != "3" ||
		res["subject"] != "plain subject" || // read leg keeps RAW headers (v1)
		res["from"] != "daily@example.com" ||
		res["date"] != "Mon, 21 Dec 2026 11:00:00 +0000" ||
		res["body"] != "multipart body" { // walker: first text/plain, CTE decoded
		t.Fatalf("read result: %v", res)
	}
}

// TestEmailSshLegCommandShape: the stub ssh records argv+stdin and prints a
// canned result; the transport pipes the VERBATIM v1 script on stdin with the
// json-quoted env prefix riding the remote command line.
func TestEmailSshLegCommandShape(t *testing.T) {
	dir := t.TempDir()
	stub := filepath.Join(dir, "ssh")
	stubScript := fmt.Sprintf("#!/bin/sh\n"+
		"printf '%%s\\n' \"$@\" > %q\n"+
		"cat > %q\n"+
		"echo '{\"emails\": [], \"folder\": \"INBOX\", \"count\": 0, \"account\": \"ssh-user\"}'\n",
		filepath.Join(dir, "argv.txt"), filepath.Join(dir, "stdin.txt"))
	if err := os.WriteFile(stub, []byte(stubScript), 0o755); err != nil {
		t.Fatalf("stub: %v", err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("EMAIL_IMAP_HOST", "")
	t.Setenv("MAIL2_HOST", "mail2.internal")
	t.Setenv("MAIL2_USER", "mailrunner")
	t.Setenv("SSH_KEY_PATH", "/keys/id_ed25519")
	t.Setenv("EMAIL_PASSWORD", fakePass)

	ad := &collect.EmailInboxAdapter{}
	out := ad.Invoke("email.check", map[string]any{"account_id": "owner", "limit": 5})
	if out["transport"] != "ssh" {
		t.Fatalf("transport: %v", out)
	}
	if resultOf(t, out)["account"] != "ssh-user" {
		t.Fatalf("ssh result passed through: %v", out)
	}
	argvRaw, err := os.ReadFile(filepath.Join(dir, "argv.txt"))
	if err != nil {
		t.Fatalf("argv: %v", err)
	}
	args := strings.Split(strings.TrimSpace(string(argvRaw)), "\n")
	want := []string{"-i", "/keys/id_ed25519", "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		"mailrunner@mail2.internal",
		// EMAIL_USER unset: the owner address falls back to owner@example.com
		"EMAIL_PASS=\"" + fakePass + "\" EMAIL_USER=\"owner@example.com\" " +
			"IMAP_HOST=\"127.0.0.1\" IMAP_PORT=\"993\" LIMIT=\"5\" python3 -"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("ssh argv: %q", args)
	}
	stdinRaw, _ := os.ReadFile(filepath.Join(dir, "stdin.txt"))
	piped := string(stdinRaw)
	if !strings.Contains(piped, "decode_header") ||
		!strings.Contains(piped, "BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)]") ||
		!strings.Contains(piped, "import imaplib, email, json, os") {
		t.Fatalf("v1 _LIST_SCRIPT not piped verbatim: %.120s", piped)
	}
}

func TestEmailNotConfigured503(t *testing.T) {
	// password present so the missing-password refusal is passed and the
	// UNCONFIGURED TRANSPORT branch renders the honest 503 (v1 ssh-leg json)
	for _, k := range []string{"EMAIL_IMAP_HOST", "MAIL2_HOST", "MAIL2_USER", "SSH_KEY_PATH"} {
		t.Setenv(k, "")
	}
	t.Setenv("EMAIL_PASSWORD", fakePass)
	h := frameworkApp(t)
	t.Setenv("PIXEL_API_TOKEN", "tok-imap") // AFTER frameworkApp: baseSecrets wipes tokens
	got := do(t, h, "GET", "/api/v1/email/check?account=owner", bearer("tok-imap"), nil)
	if got.status != 503 || !strings.Contains(got.body, "mail transport not configured") {
		t.Fatalf("unconfigured route: %d %s", got.status, got.body)
	}
}

func TestEmailProbeParity(t *testing.T) {
	// unconfigured → v1 raises → observed null (nil here)
	t.Setenv("EMAIL_IMAP_HOST", "")
	t.Setenv("MAIL2_HOST", "")
	if p := (&collect.EmailInboxAdapter{}).Probe(); p != nil {
		t.Fatalf("unconfigured probe must be nil: %v", p)
	}
	// ssh-configured → honest offline dict (v1 probe returns, no raise)
	t.Setenv("MAIL2_HOST", "mail2.internal")
	t.Setenv("MAIL2_USER", "mailrunner")
	t.Setenv("SSH_KEY_PATH", "/keys/id_ed25519")
	if p := (&collect.EmailInboxAdapter{}).Probe(); p == nil || p["online"] != false {
		t.Fatalf("ssh-configured probe: %v", p)
	}
	// the SSL-always quirk (email_read.py:276-279): with EMAIL_IMAP_TLS=0 the
	// READ legs go plain but the probe still dials SSL → fails against the
	// plain fake server. A TLS=0-respecting probe would SUCCEED — this pin is
	// the proof the quirk was ported verbatim.
	t.Setenv("MAIL2_HOST", "")
	addr, stop := fakeImapServer(t)
	defer stop()
	host, port, _ := net.SplitHostPort(addr)
	t.Setenv("EMAIL_IMAP_HOST", host)
	t.Setenv("EMAIL_IMAP_PORT", port)
	t.Setenv("EMAIL_IMAP_TLS", "0")
	if p := (&collect.EmailInboxAdapter{}).Probe(); p == nil || p["online"] != false {
		t.Fatalf("SSL-always quirk: %v", p)
	}
}

// TestEmailGoldenPython: v1's _imap_runner legs AND probe against the SAME
// fake server; every result DeepEqual to this stack's outputs.
func TestEmailGoldenPython(t *testing.T) {
	if testing.Short() {
		t.Skip("golden")
	}
	addr, stop := fakeImapServer(t)
	defer stop()
	emailEnv(t, addr)
	host, port, _ := net.SplitHostPort(addr)

	var repo string
	for _, cand := range []string{
		filepath.Join("..", "pixel-startup"),
		filepath.Join("..", "..", "pixel-startup"),
	} {
		if abs, absErr := filepath.Abs(cand); absErr == nil {
			if _, statErr := os.Stat(filepath.Join(abs, "src", "pixel_startup", "main.py")); statErr == nil {
				repo = abs
				break
			}
		}
	}
	if repo == "" {
		t.Skip("v1 baseline repo not found")
	}
	uv := pythonToolchain(t)

	pyScript := `import json, os, sys
sys.path.insert(0, os.environ["V1_SRC"])
from pixel_startup.integrations import email_read as er
host, port = os.environ["GHOST"], os.environ["GPORT"]
env = {"IMAP_HOST": host, "IMAP_PORT": port,
       "EMAIL_USER": os.environ["GUSER"], "EMAIL_PASS": os.environ["GPASS"],
       "LIMIT": "2"}
listleg = json.loads(er._imap_runner(host, port, "LIST_SCRIPT", env))
readleg = json.loads(er._imap_runner(host, port, "READ_SCRIPT", dict(env, MESSAGE_ID="3")))
os.environ["EMAIL_IMAP_HOST"] = host
os.environ["EMAIL_IMAP_PORT"] = port
os.environ["EMAIL_IMAP_TLS"] = "0"
probeleg = er.EmailInboxAdapter().probe()
print(json.dumps({"list": listleg, "read": readleg, "probe": probeleg}))`

	cmd := exec.Command(uv, "run", "--project", repo, "python", "-c", pyScript)
	cmd.Dir = t.TempDir() // no .env in cwd — env-only Settings (census §3)
	cmd.Env = []string{
		"V1_SRC=" + filepath.Join(repo, "src"),
		"GHOST=" + host, "GPORT=" + port,
		"GUSER=" + fakeUser, "GPASS=" + fakePass,
		"EMAIL_IMAP_TLS=0",
		"EMAIL_USER=" + fakeUser, "EMAIL_PASSWORD=" + fakePass,
		"PATH=" + os.Getenv("PATH"),
		"HOME=" + os.Getenv("HOME"),
	}
	combined, err := cmd.CombinedOutput()
	if err != nil {
		t.Skipf("python golden unavailable: %v (%s)", err, string(combined))
	}
	lines := strings.Split(strings.TrimSpace(string(combined)), "\n")
	var want map[string]any
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &want); err != nil {
		t.Fatalf("unparseable: %v (%s)", err, lines[len(lines)-1])
	}

	ad := &collect.EmailInboxAdapter{} // the same fake server, this stack
	if got := resultOf(t, ad.Invoke("email.check", map[string]any{"account_id": "owner", "limit": 2})); !reflect.DeepEqual(got, want["list"]) {
		t.Fatalf("list leg\n go=%v\n v1=%v", got, want["list"])
	}
	if got := resultOf(t, ad.Invoke("email.read", map[string]any{"account_id": "owner", "message_id": "3"})); !reflect.DeepEqual(got, want["read"]) {
		t.Fatalf("read leg\n go=%v\n v1=%v", got, want["read"])
	}
	if got := (&collect.EmailInboxAdapter{}).Probe(); !reflect.DeepEqual(got, want["probe"]) {
		t.Fatalf("probe\n go=%v\n v1=%v", got, want["probe"])
	}
}
