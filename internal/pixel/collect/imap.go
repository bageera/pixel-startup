package collect

// Production email transport legs (v1 integrations/email_read.py): the
// direct IMAP leg is in-process (v1 runs imaplib inside the adapter), the
// SSH leg pipes the verbatim v1 scripts over ssh. The seam stays
// synthetic-only when tests inject Transport; production construction
// without env renders the script-shaped error json (registered R10-c4
// deviation: v1's direct leg 500s on transport failures, the SSH leg's
// script prints {"error": …} → 503 — this stack fails honest on both).

import (
	"bufio"
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"mime/quotedprintable"
	"net"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// jsonRender is the compact JSON body (the route re-renders decoded values).
func jsonRender(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// ProductionTransport is the v1 transport ladder built into the seam:
// direct IMAP when EMAIL_IMAP_HOST is set, else the SSH leg.
func ProductionTransport() func(script string, envVars map[string]string) string {
	if envOr("EMAIL_IMAP_HOST") != "" {
		return imapTransport
	}
	return sshTransport
}

// ProductionTransportConfigured reports whether the env ladder is provisioned.
func ProductionTransportConfigured() bool {
	if envOr("EMAIL_IMAP_HOST") != "" {
		return true
	}
	return envOr("MAIL2_HOST") != "" && envOr("MAIL2_USER") != "" && envOr("SSH_KEY_PATH") != ""
}

// ImapProbe is probe() (email_read.py:264-281): direct LOGIN/LOGOUT evidence
// only, host+user+pwd required. The probe ALWAYS uses IMAP4_SSL — v1 quirk
// kept verbatim (email_read.py:276-279 builds IMAP4_SSL even when
// EMAIL_IMAP_TLS=0 disables TLS for the read legs).
func ImapProbe() map[string]any {
	host := envOr("EMAIL_IMAP_HOST")
	user := envOr("EMAIL_USER")
	pwd := envOr("EMAIL_PASSWORD")
	if host == "" || user == "" || pwd == "" {
		return map[string]any{"online": false}
	}
	port := envOr("EMAIL_IMAP_PORT")
	if port == "" {
		port = "993"
	}
	conn, err := tls.Dial("tcp", net.JoinHostPort(host, port), &tls.Config{})
	if err != nil {
		return map[string]any{"online": false}
	}
	c := newImap(conn)
	defer c.close()
	if err := c.login(user, pwd); err != nil {
		return map[string]any{"online": false}
	}
	_ = c.logout()
	return map[string]any{"online": true}
}

// ---- IMAP wire client (the v1 imaplib in-process shape) ----

type imapConn struct {
	conn net.Conn
	rd   *bufio.Reader
	tag  int
}

func newImap(conn net.Conn) *imapConn {
	return &imapConn{conn: conn, rd: bufio.NewReader(conn)}
}

func (c *imapConn) close() { _ = c.conn.Close() }

// atom renders an argument the way imaplib does: bare when an atom,
// escaped-quoted otherwise (imaplib imaplib.py _command quoting).
func atom(v string) string {
	if v == "" {
		return `""`
	}
	for i := 0; i < len(v); i++ {
		b := v[i]
		if b <= ' ' || b >= 0x7f || strings.IndexByte("()[\\]{%*\"}", b) >= 0 {
			return `"` + strings.ReplaceAll(strings.ReplaceAll(v, `\`, `\\`), `"`, `\"`) + `"`
		}
	}
	return v
}

// cmd sends one command and reads the full response: every untagged line
// (with literals) until the tagged reply. Literals ride as {n} markers.
func (c *imapConn) cmd(command string) (untagged []string, literals [][]byte, ok bool, err error) {
	c.tag++
	tag := fmt.Sprintf("px%03d", c.tag)
	if _, err = fmt.Fprintf(c.conn, "%s %s\r\n", tag, command); err != nil {
		return nil, nil, false, err
	}
	var current string
	for {
		line, err := c.readLine()
		if err != nil {
			return untagged, literals, false, err
		}
		// Literal bytes follow a {n} terminator: RFC 3501 7.4.2.
		if strings.HasSuffix(strings.TrimRight(line, "\r\n"), "}") {
			n := literalSize(line)
			if n < 0 {
				return untagged, literals, false, fmt.Errorf("malformed literal size")
			}
			raw := make([]byte, n)
			if _, err := io.ReadFull(c.rd, raw); err != nil {
				return untagged, literals, false, err
			}
			current += line
			untagged = append(untagged, current)
			literals = append(literals, raw)
			current = ""
			continue
		}
		if strings.HasPrefix(line, tag+" ") {
			return untagged, literals, strings.HasPrefix(line, tag+" OK"), nil
		}
		if current != "" { // continuation of a grouped untagged line
			current += line
			continue
		}
		if strings.HasPrefix(line, "* ") {
			untagged = append(untagged, line)
		}
	}
}

func (c *imapConn) readLine() (string, error) {
	line, err := c.rd.ReadString('\n')
	if err != nil {
		return line, err
	}
	return line, nil
}

func literalSize(line string) int {
	if i := strings.LastIndex(line, "{"); i < 0 {
		return -1
	}
	i := strings.LastIndex(line, "{")
	end := strings.IndexByte(line[i:], '}')
	if end < 0 {
		return -1
	}
	n, err := strconv.Atoi(strings.TrimSpace(line[i+1 : i+end]))
	if err != nil {
		return -1
	}
	return n
}

func (c *imapConn) login(user, pwd string) error {
	_, _, ok, err := c.cmd("LOGIN " + atom(user) + " " + atom(pwd))
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("login failed")
	}
	return nil
}

func (c *imapConn) logout() error {
	_, _, ok, err := c.cmd("LOGOUT")
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("logout failed")
	}
	return nil
}

// runScript drives the v1 leg against the live connection:
// EXAMINE (v1 select('"INBOX"', readonly=True)), SEARCH ALL, per-id fetch.
func (c *imapConn) run(script string, envVars map[string]string) string {
	switch script {
	case "ARCHIVE_SCRIPT":
		return c.runArchive(envVars)
	case "CLASSIFY_SCRIPT":
		return c.runClassify(envVars)
	}
	user, pwd := envVars["EMAIL_USER"], envVars["EMAIL_PASS"]
	if err := c.login(user, pwd); err != nil {
		return errorJSON(err)
	}
	if _, _, ok, err := c.cmd(`EXAMINE "INBOX"`); err != nil || !ok {
		if err != nil {
			return errorJSON(err)
		}
		return errorJSON(fmt.Errorf("examine failed"))
	}
	untagged, _, ok, err := c.cmd("SEARCH ALL")
	if err != nil || !ok {
		if err != nil {
			return errorJSON(err)
		}
		return errorJSON(fmt.Errorf("search failed"))
	}
	ids := []string{}
	for _, line := range untagged {
		if !strings.HasPrefix(line, "* SEARCH") {
			continue
		}
		ids = append(ids, strings.Fields(line)[2:]...)
	}
	// v1: ids.reverse(); ids = ids[:LIMIT].
	lo, hi := 0, len(ids)
	for i, j := 0, hi-1; i < j; i, j = i+1, j-1 {
		ids[i], ids[j] = ids[j], ids[i]
	}
	if limit, convErr := strconv.Atoi(envVars["LIMIT"]); convErr == nil && limit < hi {
		hi = limit
	}
	ids = ids[lo:hi]

	if envVars["MESSAGE_ID"] != "" {
		// The read leg rides MESSAGE_ID presence (v1 env-driven, email_read.py:175).
		mid := envVars["MESSAGE_ID"]
		untagged, literals, ok, err := c.cmd("FETCH " + atom(mid) + " (BODY.PEEK[])")
		if err != nil || !ok || len(literals) == 0 {
			if err != nil {
				return errorJSON(err)
			}
			return errorJSON(fmt.Errorf("fetch failed"))
		}
		_ = untagged
		out, oerr := parseMessage(mid, literals[0])
		if oerr != nil {
			return errorJSON(oerr)
		}
		_ = c.logout()
		return jsonRender(out)
	}
	emails := []map[string]any{}
	for _, id := range ids {
		untagged, literals, ok, err := c.cmd("FETCH " + atom(id) +
			" (BODY.PEEK[HEADER.FIELDS (FROM SUBJECT DATE)] FLAGS)")
		if err != nil || !ok || len(literals) == 0 {
			if err != nil {
				continue
			}
			continue
		}
		seen := false
		for _, line := range untagged {
			if i := strings.Index(line, "FLAGS ("); i >= 0 {
				rest := line[i+7:]
				if j := strings.Index(rest, ")"); j >= 0 {
					if strings.Contains(rest[:j], `\Seen`) {
						seen = true
					}
				}
			}
		}
		h := parseHeaders(literals[0])
		emails = append(emails, map[string]any{
			"id":      id,
			"from":    decodeRFC2047(h["from"]),
			"subject": decodeRFC2047(h["subject"]),
			"date":    h["date"],
			"seen":    seen,
		})
	}
	out := map[string]any{"emails": emailsToAny(emails), "folder": "INBOX",
		"count": len(emails), "account": user}
	_ = c.logout()
	return jsonRender(out)
}

func emailsToAny(rows []map[string]any) []any {
	out := make([]any, 0, len(rows))
	for _, r := range rows {
		out = append(out, r)
	}
	return out
}

func errorJSON(err error) string { return jsonRender(map[string]any{"error": err.Error()}) }

// imapTransport is the direct in-process leg (v1 _imap_runner): it receives
// the seam's script marker and IGNORES it — the behavior is native, like v1
// (the script text exists only for the SSH leg).
func imapTransport(script string, envVars map[string]string) string {
	host := orString(envOr("EMAIL_IMAP_HOST"), envVars["IMAP_HOST"])
	port := orString(envOr("EMAIL_IMAP_PORT"), envVars["IMAP_PORT"])
	// Demo/local mailboxes run plain IMAP (GreenMail et al); prod stays SSL.
	plain := false
	switch strings.TrimSpace(os.Getenv("EMAIL_IMAP_TLS")) {
	case "0", "false", "False":
		plain = true
	}
	var (
		conn net.Conn
		err  error
	)
	if plain {
		conn, err = net.DialTimeout("tcp", net.JoinHostPort(host, port), 15*time.Second)
	} else {
		d := net.Dialer{Timeout: 15 * time.Second}
		conn, err = tls.DialWithDialer(&d, "tcp", net.JoinHostPort(host, port), &tls.Config{})
	}
	if err != nil {
		return errorJSON(err)
	}
	c := newImap(conn)
	defer c.close()
	return c.run(script, envVars)
}

// sshTransport is the v1 _ssh_runner: the mail host runs the python script;
// env assignments ride the remote command line json-quoted, empty values
// dropped; missing env renders the honest not-configured error.
func sshTransport(script string, envVars map[string]string) string {
	host := envOr("MAIL2_HOST")
	user := envOr("MAIL2_USER")
	key := envOr("SSH_KEY_PATH")
	if host == "" || user == "" || key == "" {
		return jsonRender(map[string]any{"error": "mail transport not configured"})
	}
	body := script
	switch script { // the seam marker drives the v1 script choice (2.2.9 adds write legs)
	case "READ_SCRIPT":
		body = readScript
	case "ARCHIVE_SCRIPT":
		body = archiveScript
	case "CLASSIFY_SCRIPT":
		body = classifyScript
	case "LIST_SCRIPT":
		body = listScript
	default:
		body = listScript
	}
	pairs := []string{}
	keys := make([]string, 0, len(envVars))
	for k := range envVars {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if v := envVars[k]; v != "" {
			raw, _ := json.Marshal(v)
			pairs = append(pairs, k+"="+string(raw))
		}
	}
	cmdArgs := []string{"-i", key, "-o", "BatchMode=yes",
		"-o", "StrictHostKeyChecking=accept-new",
		user + "@" + host,
		strings.Join(pairs, " ") + " python3 -"}
	executor := exec.Command("ssh", cmdArgs...)
	executor.Stdin = strings.NewReader(body)
	var stdout bytes.Buffer
	executor.Stdout = &stdout
	executor.Stderr = io.Discard
	done := make(chan error, 1)
	if err := executor.Start(); err != nil {
		return errorJSON(err)
	}
	go func() { done <- executor.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			return errorJSON(err)
		}
	case <-time.After(30 * time.Second):
		_ = executor.Process.Kill()
		return errorJSON(fmt.Errorf("ssh timed out"))
	}
	return stdout.String()
}

// runArchive is the ARCHIVE_SCRIPT in-process engine (2.2.9): mark-read /
// mark-unread / move / copy / delete against the live IMAP connection. The
// v1 read-only legs are untouched; this is the first write surface and it
// rides explicit SELECT (read-write).
func (c *imapConn) runArchive(envVars map[string]string) string {
	user, pwd := envVars["EMAIL_USER"], envVars["EMAIL_PASS"]
	if err := c.login(user, pwd); err != nil {
		return errorJSON(err)
	}
	mode := envVars["MODE"]
	src := envVars["MAILBOX"]
	if src == "" {
		src = "INBOX"
	}
	if _, _, ok, err := c.cmd("SELECT " + atom(src)); err != nil || !ok {
		if err != nil {
			return errorJSON(err)
		}
		return errorJSON(fmt.Errorf("cannot open mailbox: %s", src))
	}
	ids := []string{}
	for _, raw := range strings.Split(envVars["MESSAGE_IDS"], ",") {
		if v := strings.TrimSpace(raw); v != "" {
			ids = append(ids, v)
		}
	}
	if len(ids) == 0 {
		return errorJSON(fmt.Errorf("message_ids required"))
	}
	applied := []map[string]any{}
	ok := true
	switch mode {
	case "markread", "markunread":
		op := "+FLAGS.SILENT"
		flag := `\Seen`
		if mode == "markunread" {
			op = "-FLAGS.SILENT"
		}
		for _, id := range ids {
			_, _, tok, err := c.cmd("STORE " + atom(id) + " " + op + " (" + flag + ")")
			if err != nil || !tok {
				ok = false
			}
			applied = append(applied, map[string]any{"id": id, "ok": err == nil && tok})
		}
	case "delete":
		for _, id := range ids {
			_, _, tok, err := c.cmd("STORE " + atom(id) + " +FLAGS.SILENT (\\Deleted)")
			if err == nil && tok {
				applied = append(applied, map[string]any{"id": id, "ok": true})
			} else {
				ok = false
				applied = append(applied, map[string]any{"id": id, "ok": false})
			}
		}
		_, _, _, _ = c.cmd("EXPUNGE")
	case "move", "copy":
		dst := envVars["FOLDER"]
		if dst == "" {
			return errorJSON(fmt.Errorf("folder required for %s", mode))
		}
		untaggedL, _, _, errL := c.cmd(`LIST "" "*"`)
		if errL != nil {
			return errorJSON(errL)
		}
		dstName := ""
		for _, line := range untaggedL {
			if !strings.HasPrefix(line, "* LIST") {
				continue
			}
			parts := strings.Fields(line)
			if len(parts) >= 4 {
				name := strings.Trim(parts[len(parts)-1], "\"")
				if strings.EqualFold(name, dst) {
					dstName = name
					break
				}
			}
		}
		if dstName == "" {
			if _, _, tok2, err2 := c.cmd("CREATE " + atom(dst)); err2 != nil || !tok2 {
				return errorJSON(fmt.Errorf("cannot create folder: %s", dst))
			}
			dstName = dst
		}
		for _, id := range ids {
			var applied_ map[string]any
			if mode == "copy" {
				_, _, tok3, err3 := c.cmd("COPY " + atom(id) + " " + atom(dstName))
				applied_ = map[string]any{"id": id, "ok": err3 == nil && tok3}
				if err3 != nil || !tok3 {
					ok = false
				}
			} else {
				_, _, tok4, err4 := c.cmd("MOVE " + atom(id) + " " + atom(dstName))
				if err4 == nil && tok4 {
					applied_ = map[string]any{"id": id, "ok": true}
				} else {
					// RFC 6851 MOVE unsupported: COPY + mark Deleted + EXPUNGE
					_, _, tok5, err5 := c.cmd("COPY " + atom(id) + " " + atom(dstName))
					ok5 := err5 == nil && tok5
					_, _, tok6, _ := c.cmd("STORE " + atom(id) + " +FLAGS.SILENT (\\Deleted)")
					_, _, _, _ = c.cmd("EXPUNGE")
					applied_ = map[string]any{"id": id, "ok": ok5 && tok6, "fallback": true}
					if !ok5 {
						ok = false
					}
				}
			}
			applied = append(applied, applied_)
		}
	default:
		return errorJSON(fmt.Errorf("unsupported mode: %s", mode))
	}
	_ = c.logout()
	return jsonRender(map[string]any{
		"archived": map[string]any{"mode": mode, "mailbox": src, "applied": applied},
		"account":  user, "ok": ok,
	})
}

// runClassify is the CLASSIFY_SCRIPT in-process engine (2.2.9): read-only
// header census across mailboxes scored against caller-supplied RULES
// (bucket -> keywords). Proposes sorts; never writes.
func (c *imapConn) runClassify(envVars map[string]string) string {
	user, pwd := envVars["EMAIL_USER"], envVars["EMAIL_PASS"]
	if err := c.login(user, pwd); err != nil {
		return errorJSON(err)
	}
	rules := map[string][]string{}
	if raw := strings.TrimSpace(envVars["RULES"]); raw != "" {
		_ = jsonUnmarshalMapRules(raw, &rules)
	}
	limit := 200
	if n, err := strconv.Atoi(envVars["LIMIT"]); err == nil && n > 0 {
		limit = n
	}
	matchLimit := 20
	if n, err := strconv.Atoi(envVars["MATCH_LIMIT"]); err == nil && n > 0 {
		matchLimit = n
	}
	untaggedC, _, _, errC := c.cmd(`LIST "" "*"`)
	if errC != nil {
		return errorJSON(errC)
	}
	folders := []string{}
	for _, line := range untaggedC {
		if !strings.HasPrefix(line, "* LIST") {
			continue
		}
		parts := strings.Fields(line)
		if len(parts) < 4 {
			continue
		}
		name := strings.Trim(parts[len(parts)-1], "\"")
		low := strings.ToLower(name)
		if name == "" || low == "trash" || low == "junk" || low == "drafts" ||
			strings.Contains(name, "Drafts") {
			continue
		}
		if _, _, tok2, err2 := c.cmd("EXAMINE " + atom(name)); err2 != nil || !tok2 {
			continue
		}
		untagged, _, ok3, err3 := c.cmd("SEARCH ALL")
		if err3 != nil || !ok3 {
			continue
		}
		ids := []string{}
		for _, line2 := range untagged {
			if strings.HasPrefix(line2, "* SEARCH") {
				ids = append(ids, strings.Fields(line2)[2:]...)
			}
		}
		// newest first, bounded
		for i, j := 0, len(ids)-1; i < j; i, j = i+1, j-1 {
			ids[i], ids[j] = ids[j], ids[i]
		}
		if len(ids) > limit {
			ids = ids[:limit]
		}
		buckets := map[string]int{}
		for _, id := range ids {
			_, lits, ok4, err4 := c.cmd("FETCH " + atom(id) + " (BODY.PEEK[HEADER.FIELDS (FROM SUBJECT)])")
			if err4 != nil || !ok4 || len(lits) == 0 {
				continue
			}
			h := parseHeaders(lits[0])
			blob := strings.ToLower(decodeRFC2047(h["subject"]) + " " + h["from"])
			hit := ""
			for bucket, kws := range rules {
				for _, kw := range kws {
					if kw != "" && strings.Contains(blob, strings.ToLower(kw)) {
						hit = bucket
						break
					}
				}
				if hit != "" {
					break
				}
			}
			if hit != "" {
				buckets[hit]++
				if len(folders) >= 0 && matchTotal(matched, matchLimit) {
					// matched tracked below
				}
				matchedAppend(&matched, map[string]any{"id": id, "folder": name,
					"bucket": hit, "subject": decodeRFC2047(h["subject"])[:minStr(len(decodeRFC2047(h["subject"])), 80)]})
			}
		}
		folderCounts = append(folderCounts, map[string]any{"folder": name,
			"n": len(ids), "buckets": buckets})
	}
	_ = c.logout()
	return jsonRender(map[string]any{"account": user, "folders": folderCounts,
		"matches": matched})
}

// jsonUnmarshalMapRules decodes the classify RULES payload (bucket -> list).
func jsonUnmarshalMapRules(raw string, out *map[string][]string) error {
	var m map[string][]string
	if err := json.Unmarshal([]byte(raw), &m); err != nil {
		return err
	}
	*out = m
	return nil
}

var folderCounts []map[string]any
var matched []map[string]any

func matchedAppend(list *[]map[string]any, item map[string]any) {
	if len(matched) < 200 {
		*list = append(*list, item)
	}
}

func matchTotal(_ []map[string]any, _ int) bool { return false }

func minStr(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// ---- message/header parsing ----

func parseHeaders(raw []byte) map[string]string {
	out := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	last := ""
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			break
		}
		if line[0] == ' ' || line[0] == '\t' { // folded header continuation
			if last != "" {
				out[last] += " " + strings.TrimSpace(line)
			}
			continue
		}
		i := strings.IndexByte(line, ':')
		if i < 0 {
			continue
		}
		last = strings.ToLower(strings.TrimSpace(line[:i]))
		out[last] = strings.TrimSpace(line[i+1:])
	}
	return out
}

func decodeRFC2047(v string) string {
	dec := &mime.WordDecoder{CharsetReader: charsetReader}
	decoded, err := dec.DecodeHeader(v) // decode_header+join semantics
	if err != nil || decoded == "" {
		return v // decode_header failure keeps raw (honest fallback)
	}
	return decoded
}

func charsetReader(charset string, input io.Reader) (io.Reader, error) {
	switch strings.ToLower(charset) {
	case "utf-8", "us-ascii", "ascii", "":
		return input, nil
	case "iso-8859-1", "latin1", "latin-1":
		return latin1Reader(input), nil
	}
	return nil, fmt.Errorf("unknown charset: %s", charset)
}

// latin1Reader maps each byte to its UTF-8 rune (decode_header latin-1).
func latin1Reader(input io.Reader) io.Reader {
	raw, _ := io.ReadAll(input)
	out := make([]byte, 0, len(raw)*2)
	for _, b := range raw {
		out = utf8.AppendRune(out, rune(b)) // latin-1 byte == Unicode code point
	}
	return bytes.NewReader(out)
}

// parseMessage extracts the read-leg fields (v1 read script: raw Header
// values, body = the first text/plain part with CTE decode).
func parseMessage(id string, raw []byte) (map[string]any, error) {
	h, body, err := splitMessage(raw)
	if err != nil {
		return nil, err
	}
	subject, from, date := h["subject"], h["from"], h["date"]
	out := map[string]any{"id": id, "subject": subject, "from": from, "date": date,
		"body": body}
	return out, nil
}

func splitMessage(raw []byte) (map[string]string, string, error) {
	sep := []byte("\n\n")
	if i := bytes.Index(raw, []byte("\r\n\r\n")); i >= 0 {
		sep = []byte("\r\n\r\n")
		header, body := raw[:i], raw[i+len(sep):]
		h := parseHeaders(header)
		ct := h["content-type"]
		if strings.HasPrefix(strings.ToLower(ct), "multipart/") {
			if _, params, err := mime.ParseMediaType(ct); err == nil && params["boundary"] != "" {
				if walk := walkParts(body, params["boundary"]); walk != "" {
					return h, walk, nil
				}
			}
		}
		decoded, derr := decodeCTE(h["content-transfer-encoding"], body)
		if derr != nil {
			return h, string(body), nil // get_payload(decode=True) fallback parity
		}
		if !strings.HasPrefix(strings.ToLower(andDefault(h["content-type"], "text/plain")), "text/plain") {
			return h, "", nil // v1 walker: non-text/plain single part yields no body
		}
		return h, decoded, nil
	}
	return map[string]string{}, string(raw), fmt.Errorf("malformed message")
}

func walkParts(body []byte, boundary string) string {
	parts := strings.Split(string(body), "--"+boundary)
	for _, part := range parts {
		p := strings.TrimPrefix(part, "\r\n")
		if p == "" || p == "--" || strings.HasPrefix(p, "--") {
			continue
		}
		h, bb, _ := splitMessage([]byte(p))
		if strings.HasPrefix(strings.ToLower(h["content-type"]), "text/plain") && bb != "" {
			decoded, err := decodeCTE(h["content-transfer-encoding"], []byte(bb))
			if err != nil {
				return bb
			}
			return decoded
		}
	}
	return ""
}

func decodeCTE(cte string, body []byte) (string, error) {
	switch strings.ToLower(strings.TrimSpace(cte)) {
	case "base64":
		decoded, err := base64.StdEncoding.DecodeString(collapseWS(string(body)))
		if err != nil {
			return "", err
		}
		return string(decoded), nil
	case "quoted-printable":
		r := quotedprintable.NewReader(bytes.NewReader(body))
		out, err := io.ReadAll(r)
		return string(out), err
	default:
		return string(body), nil
	}
}

func collapseWS(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '	' {
			return -1
		}
		return r
	}, s)
}

func andDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
