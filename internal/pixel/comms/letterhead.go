package comms

// letterhead.go — Nocturnal Inc email letterhead for Pixel Office outbound email.
//
// Pulls branding from nocturnalinc.com (verified 2026-12-29):
//   - Navy #111844 (primary), Accent #4b5694, Mist #f7f5f0, Fog #d9d5c9
//   - Instrument Sans font family
//   - Logo at https://nocturnalinc.com/images/nocturnal/logo.png
//   - Tagline: "Digital platforms built for reliability, security, and scale."
//
// The letterhead wraps any outbound email body in a table-based, email-client-
// safe HTML template with header (navy + logo), accent bar, meta bar, body
// content, optional CTA, and footer (navy + contact + legal links).
//
// Integration point: EmailAdapter.ComposeDraft in collect/adapters.go calls
// ApplyLetterhead() to wrap the body before draft creation. The template
// variables are populated from the draft context.

import (
	"fmt"
	"strings"
	"time"
)

// LetterheadData holds the variables injected into the email template.
type LetterheadData struct {
	Preheader  string // Hidden preview text for inbox
	Date       string // Human-readable date (e.g. "December 29, 2026")
	ReportType string // Report classification (e.g. "Monthly Budget")
	Subject    string // Main heading
	Summary    string // One-line summary under subject
	Body       string // Full HTML body content
	CTAVisible bool   // Whether to show the CTA button
	CTAURL     string // Call-to-action link
	CTALabel   string // CTA button text
	Recipient  string // Recipient for footer note
}

// HTMLLetterhead is the table-based, email-client-safe HTML template.
// Brand colors: navy #111844, accent #4b5694, mist #f7f5f0, fog #d9d5c9.
const HTMLLetterhead = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="x-apple-disable-message-reformatting"></head>
<body style="margin:0;padding:0;background-color:#f7f5f0;font-family:'Instrument Sans','Segoe UI',system-ui,-apple-system,sans-serif;color:#111844;">
<div style="display:none;max-height:0;overflow:hidden;opacity:0;mso-hide:all;">{{PREHEADER}}</div>
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0" style="background-color:#f7f5f0;"><tr><td align="center" style="padding:24px 16px;">
<table role="presentation" width="600" cellpadding="0" cellspacing="0" style="width:600px;max-width:600px;background-color:#ffffff;border-radius:8px;overflow:hidden;box-shadow:0 1px 3px rgba(17,24,68,0.08);">
<tr><td style="background-color:#111844;padding:28px 40px;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr>
<td style="vertical-align:middle;"><img src="https://nocturnalinc.com/images/nocturnal/logo.png" alt="Nocturnal Inc" width="180" style="display:block;border:0;outline:none;text-decoration:none;max-width:180px;height:auto;"></td>
<td align="right" style="vertical-align:middle;"><span style="font-size:11px;letter-spacing:1.5px;text-transform:uppercase;color:#d9d5c9;font-weight:600;">{{REPORT_TYPE}}</span></td>
</tr></table></td></tr>
<tr><td style="background-color:#4b5694;font-size:0;line-height:0;height:4px;">&nbsp;</td></tr>
<tr><td style="background-color:#eef1f7;padding:16px 40px;border-bottom:1px solid #d9d5c9;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr><td style="font-size:12px;color:#4b5694;"><strong>From:</strong> Pixel Office &nbsp;&middot;&nbsp; <strong>Date:</strong> {{DATE}} &nbsp;&middot;&nbsp; <strong>Report:</strong> {{REPORT_TYPE}}</td></tr></table>
</td></tr>
<tr><td style="padding:36px 40px 24px 40px;">
<h1 style="margin:0 0 8px 0;font-size:22px;font-weight:700;color:#111844;line-height:1.3;">{{SUBJECT}}</h1>
<p style="margin:0 0 24px 0;font-size:14px;color:#4b5694;line-height:1.5;">{{SUMMARY}}</p>
<hr style="border:0;border-top:1px solid #eef1f7;margin:0 0 24px 0;">
<div style="font-size:14px;line-height:1.65;color:#111844;">{{BODY}}</div>
</td></tr>
<tr><td style="padding:0 40px 32px 40px;">{{CTA_BLOCK}}</td></tr>
<tr><td style="background-color:#111844;padding:24px 40px;">
<table role="presentation" width="100%%" cellpadding="0" cellspacing="0"><tr>
<td style="vertical-align:top;"><p style="margin:0 0 4px 0;font-size:13px;font-weight:600;color:#ffffff;">Nocturnal Inc</p>
<p style="margin:0 0 8px 0;font-size:11px;color:#d9d5c9;line-height:1.5;">Digital platforms built for reliability, security, and scale.</p>
<p style="margin:0;font-size:11px;color:#d9d5c9;line-height:1.6;"><a href="mailto:support@nocturnalinc.com" style="color:#d9d5c9;text-decoration:none;">support@nocturnalinc.com</a> &nbsp;&middot;&nbsp; <a href="https://nocturnalinc.com" style="color:#d9d5c9;text-decoration:none;">nocturnalinc.com</a></p></td>
<td align="right" style="vertical-align:top;"><p style="margin:0;font-size:10px;color:#d9d5c9;line-height:1.6;text-align:right;">&copy; 2026 Nocturnal Inc<br>All rights reserved.</p></td>
</tr></table></td></tr>
<tr><td style="background-color:#0e1438;padding:12px 40px;text-align:center;"><p style="margin:0;font-size:10px;color:#d9d5c9;">
<a href="https://nocturnalinc.com/privacy" style="color:#d9d5c9;text-decoration:none;">Privacy</a> &nbsp;&middot;&nbsp;
<a href="https://nocturnalinc.com/terms" style="color:#d9d5c9;text-decoration:none;">Terms</a> &nbsp;&middot;&nbsp;
<a href="https://nocturnalinc.com/contact" style="color:#d9d5c9;text-decoration:none;">Contact</a> &nbsp;&middot;&nbsp;
<a href="https://support.nocturnalinc.com" style="color:#d9d5c9;text-decoration:none;">Support</a></p></td></tr>
</table>
<table role="presentation" width="600" cellpadding="0" cellspacing="0" style="width:600px;max-width:600px;"><tr><td align="center" style="padding:16px 0 0 0;">
<p style="margin:0;font-size:11px;color:#999999;line-height:1.4;">This report was generated by Pixel Office, an automated operations platform.<br>Sent to {{RECIPIENT}} on {{DATE}}.</p>
</td></tr></table>
</td></tr></table></body></html>`

// TextLetterhead is the plain-text fallback template.
const TextLetterhead = `NOCTURNAL INC — {{REPORT_TYPE}}
================================

From: Pixel Office
Date: {{DATE}}
Report: {{REPORT_TYPE}}

--------------------------------

{{SUBJECT}}

{{SUMMARY}}

--------------------------------

{{BODY}}

{{CTA_TEXT}}

--------------------------------

Nocturnal Inc
Digital platforms built for reliability, security, and scale.

support@nocturnalinc.com · nocturnalinc.com
© 2026 Nocturnal Inc. All rights reserved.

Privacy: https://nocturnalinc.com/privacy
Terms: https://nocturnalinc.com/terms
Contact: https://nocturnalinc.com/contact
Support: https://support.nocturnalinc.com

---
This report was generated by Pixel Office, an automated operations platform.
Sent to {{RECIPIENT}} on {{DATE}}.`

// ctaHTMLBlock builds the optional CTA button HTML.
const ctaHTMLBlock = `<table role="presentation" cellpadding="0" cellspacing="0" style="display:block;"><tr><td align="center" style="background-color:#4b5694;border-radius:6px;"><a href="%s" style="display:inline-block;padding:12px 28px;font-size:14px;font-weight:600;color:#ffffff;text-decoration:none;border-radius:6px;">%s</a></td></tr></table>`

// ApplyLetterhead wraps a plain or HTML body in the Nocturnal Inc letterhead
// template and returns the full HTML email content.
func ApplyLetterhead(data LetterheadData) string {
	if data.Date == "" {
		data.Date = time.Now().Format("January 2, 2006")
	}

	ctaBlock := ""
	ctaText := ""
	if data.CTAVisible && data.CTAURL != "" {
		ctaBlock = fmt.Sprintf(ctaHTMLBlock, data.CTAURL, data.CTALabel)
		ctaText = fmt.Sprintf("%s: %s", data.CTALabel, data.CTAURL)
	}

	html := HTMLLetterhead
	html = strings.ReplaceAll(html, "{{PREHEADER}}", data.Preheader)
	html = strings.ReplaceAll(html, "{{DATE}}", data.Date)
	html = strings.ReplaceAll(html, "{{REPORT_TYPE}}", data.ReportType)
	html = strings.ReplaceAll(html, "{{SUBJECT}}", data.Subject)
	html = strings.ReplaceAll(html, "{{SUMMARY}}", data.Summary)
	html = strings.ReplaceAll(html, "{{BODY}}", data.Body)
	html = strings.ReplaceAll(html, "{{CTA_BLOCK}}", ctaBlock)
	html = strings.ReplaceAll(html, "{{RECIPIENT}}", data.Recipient)

	_ = ctaText // used in text variant below
	return html
}

// ApplyLetterheadText wraps a plain-text body in the text letterhead fallback.
func ApplyLetterheadText(data LetterheadData) string {
	if data.Date == "" {
		data.Date = time.Now().Format("January 2, 2006")
	}

	ctaText := ""
	if data.CTAVisible && data.CTAURL != "" {
		ctaText = fmt.Sprintf("%s: %s", data.CTALabel, data.CTAURL)
	}

	text := TextLetterhead
	text = strings.ReplaceAll(text, "{{DATE}}", data.Date)
	text = strings.ReplaceAll(text, "{{REPORT_TYPE}}", data.ReportType)
	text = strings.ReplaceAll(text, "{{SUBJECT}}", data.Subject)
	text = strings.ReplaceAll(text, "{{SUMMARY}}", data.Summary)
	text = strings.ReplaceAll(text, "{{BODY}}", data.Body)
	text = strings.ReplaceAll(text, "{{CTA_TEXT}}", ctaText)
	text = strings.ReplaceAll(text, "{{RECIPIENT}}", data.Recipient)

	return text
}

// ComposeWithLetterhead builds a complete email (HTML + text) wrapped in the
// Nocturnal Inc letterhead. Returns htmlBody and textBody ready for MIME
// multipart sending.
func ComposeWithLetterhead(subject, summary, body, reportType, recipient string, cta *CTA) (string, string) {
	data := LetterheadData{
		Preheader:  summary,
		Date:       time.Now().Format("January 2, 2006"),
		ReportType: reportType,
		Subject:    subject,
		Summary:    summary,
		Body:       body,
		Recipient:  recipient,
		CTAVisible: cta != nil,
	}
	if cta != nil {
		data.CTAURL = cta.URL
		data.CTALabel = cta.Label
	}
	return ApplyLetterhead(data), ApplyLetterheadText(data)
}

// CTA is an optional call-to-action button for the letterhead.
type CTA struct {
	URL   string
	Label string
}
