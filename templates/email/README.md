# Pixel Office Email Letterhead

## Source
Branding pulled from **nocturnalinc.com** (verified 2026-12-29).

## Brand Elements

| Element | Value |
|---|---|
| Primary (Navy) | `#111844` |
| Primary Light | `#eef1f7` |
| Mist (page bg) | `#f7f5f0` |
| Fog (borders) | `#d9d5c9` |
| Accent | `#4b5694` |
| Font | Instrument Sans, Segoe UI, system-ui, sans-serif |
| Logo | `https://nocturnalinc.com/images/nocturnal/logo.png` (328KB PNG) |
| Tagline | "Digital platforms built for reliability, security, and scale." |
| Contact | support@nocturnalinc.com |
| Footer links | Privacy · Terms · Contact · Support |

## Template Files

| File | Purpose |
|---|---|
| `email-letterhead.html` | HTML email template (table-based, email-client safe) |
| `email-letterhead.txt` | Plain-text fallback |
| `logo.png` | Local copy of logo (for embedding or reference) |

## Template Variables

| Variable | Purpose | Example |
|---|---|---|
| `{{preheader}}` | Hidden preview text shown in inbox | "Monthly budget report for December 2026 is ready." |
| `{{date}}` | Date line in meta bar and footer | "December 29, 2026" |
| `{{report_type}}` | Report classification | "Monthly Budget" |
| `{{subject}}` | Main heading | "December 2026 Budget Reconciliation" |
| `{{summary}}` | One-line summary under subject | "Reconciled 3 sources: jb@ inbox, Odoo AR, Paperless receipts." |
| `{{body}}` | Full report content (HTML allowed) | Tables, lists, paragraphs |
| `{{cta_visibility}}` | Show/hide CTA button | `display:block` or `display:none` |
| `{{cta_url}}` | Call-to-action link | "https://nocturnalinc.com/reports/dec-2026" |
| `{{cta_label}}` | CTA button text | "View Full Report" |
| `{{recipient}}` | Recipient name/email in footer note | "jb@theblacktech.com" |

## Design Notes

- **Email-safe:** Table-based layout, inline styles, no CSS variables or external stylesheets — renders correctly in Gmail, Outlook, Apple Mail, and other major email clients.
- **Logo:** Referenced via absolute URL (`nocturnalinc.com/images/nocturnal/logo.png`) so it loads from the website. For email clients that block images, the alt text "Nocturnal Inc" appears in white on navy. A local copy is stored in `logo.png` for embedding as an attachment if needed.
- **Header:** Navy `#111844` with white logo (CSS `filter:brightness(0) invert(1)` only works in browser preview — in email, the logo PNG must be light-on-dark or a white version is needed).
- **Accent bar:** 4px `#4b5694` strip between header and meta bar — subtle brand element.
- **Footer:** Navy with white/mist text, matches header. Legal links in darker navy `#0e1438` strip below.
- **Width:** 600px (email standard).

## ⚠️ Logo Note

The downloaded logo (`logo.png`) is 328KB and likely the full-color version for the website. For the email header (navy background), either:
1. A white/all-white version of the logo is needed for proper visibility on the navy header
2. Or use a white header background with the colored logo
3. Or embed the logo as a base64 attachment (increases email size)

Current template uses CSS `filter:brightness(0) invert(1)` to make the logo white — this works in browser preview but **not in most email clients**. The recommended fix is to create a white version of the logo for email use.

## Usage

The Pixel Office Go backend's email send capability (`email.send` in the federation manifest, approval-gated) should use this template when sending outbound reports. The template variables can be populated by the office's report generation logic before dispatching via SMTP.

Integration path: store this template in the Pixel Office data PVC (`/app/data/templates/email-letterhead.html`) and reference it from the Go backend's email composition code.
