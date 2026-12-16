"""Seed the local demo mailbox (pixel-mail on pixelnet) via the office container.

    python3 tools/seed-mail.py            # prints the script; pipe it in:
    python3 tools/seed-mail.py | docker exec -i pixel-startup python3 -

Pure stdlib: sends real SMTP messages to the GreenMail demo accounts at
pixel-mail:3025 (the same script text the Makefile `seed-mail` target pipes
through the office container, which reaches the mail container on pixelnet).
"""
import sys

SEED = r'''
import smtplib, email.utils
from email.message import EmailMessage
MSGS = [
 ("operations", "Vivian Ortiz <billing@brightlane-supplies.com>", "Invoice #INV-20417 - October office supplies ($482.90)", "Hi,\nAttached is October's supply invoice. Terms Net-30; due Nov 12.\nTotal: $482.90\n- Vivian"),
 ("operations", " facilities <bookings@workspace-coop.net>", "Conference room C booking confirmation - Thu 10:00-11:30", "Your Thursday booking is confirmed. Visitor wifi code: WF-C224.\nThe projector remote is at reception."),
 ("operations", "Dan Keller <dan.keller@keller-pallets.com>", "Pallet delivery delayed to Friday", "Morning,\nThe pallet run slipped to Friday 8am due to a truck issue. Same dock as last time.\nApologies.\n- Dan"),
 ("operations", "Office manager <noreply@printshop-quickink.com>", "Print quote: 500 letterheads, 250 folders", "Quote attached: letterheads $118, folders $164. Quote valid 30 days. Reply to confirm."),
 ("operations", "Ana Reyes <ana.reyes@civic-energy-ops.gov>", "Energy audit schedule - site visit Nov 5", "The auditor will arrive Nov 5, 9:00. Please have meter room access ready.\nChecklist attached."),
 ("owner", "Priya Raman <priya@ramanholdings-llc.com>", "Q3 owner review - numbers for sign-off", "Jon,\nQ3 summary attached. Cash position improved; flagged two receivables over 60 days.\nLet's sync Thursday.\n- Priya"),
 ("owner", "Marcus Webb <marcus.webb@meridian-exports.com>", "Re: freight contract renewal terms", "Revised terms as discussed: 4% volume discount, 60-day settlement from Jan 1.\nSignature page pending.\n- Marcus"),
 ("owner", "Sofia Lindqvist <sofia@nordic-supply.se>", "New catalog - winter stock", "Our winter catalog is out. Bulk tiers attached. Shipping from Gothenburg, 3-4 weeks."),
 ("owner", "InsuranceDesk <claims@northshore-mutual.com>", "Claim #CL-99231: status update", "Your claim moved to underwriting review. Expected decision: 5-7 business days."),
 ("owner", "Newsletter <digest@industry-monitor.today>", "This week: freight rates soften, paper costs up", "Freight rates down 3.2% WoW. Paper board +1.8%. Diesel steady.\nFull chart set in the link."),
 ("helpdesk", "Sara Chen <sara.chen@lumenclinic.org>", "Printer jam on floor 2 - ticket #4417", "The floor-2 printer jams on duplex jobs. Ticket opened.\nTechnician window: Wed 13:00-15:00."),
 ("helpdesk", "IT notices <noreply@pixelstart.internal>", "Scheduled network maintenance - Sat 02:00-04:00", "Core switch firmware update Saturday night. Brief offline window expected."),
 ("notify", "Cron <cron@pixelstart.internal>", "Backup completed: ops.sqlite3 (2.1 MB)", "Nightly backup finished OK. Integrity check passed.\nRetention: 30 days."),
 ("notify", "Cron <cron@pixelstart.internal>", "Backup completed: graph.sqlite3 (840 KB)", "Nightly backup finished OK. Integrity check passed."),
 ("notify", "Monitor <alerts@uptime-watch.io>", "ALERT cleared: pixel-mail probe green", "The mail-endpoint probe recovered after 2 failed checks (4 min)."),
 ("contact", "New inquiry <web@pixelstart.internal>", "Website contact form: partnership request", "Form submission:\nName: Elena Vargas\nOrg: Vargas Trading Co\nMessage: interested in west-coast distribution partnership."),
 ("contact", "Elena Vargas <elena@vargastrading.com>", "Following up - partnership request", "Hi,\nFollowing up on my site form. Happy to jump on a call this week.\n- Elena"),
 ("accounts", "AP Portal <noreply@supplierpay-net.com>", "New invoice awaiting approval: $1,204.00", "Invoice INV-55021 from Brightlane Supplies awaits approval. Due Nov 20."),
 ("accounts", "Bank statements <notices@harborviewbank.com>", "October statement available", "Your October account statement (PDF) is available in online banking."),
 ("openproject", "OpenProject <notify@internal-tools.pixelstart>", "Task overdue: Q3 vendor reconciliation", "Work package 142 is overdue by 2 days. Owner: finance operations."),
 ("filtering", "Quarantine digest <noreply@mailguard.pixelstart>", "Weekly quarantine digest: 2 messages held", "Two messages held as suspicious (phishing-like). Review and release or purge."),
 ("notification", "Alerts <notify@pixelstart.internal>", "Disk usage 71% on pixel-minio volume", "MinIO data volume at 71% (3.1/4.4 GB). Review retention or expand."),
]
count = 0
for acct, frm, subj, body in MSGS:
    m = EmailMessage()
    m["From"] = frm
    m["To"] = "%s@pixelstartup.local" % acct
    m["Subject"] = subj
    m["Message-ID"] = email.utils.make_msgid(domain="pixelstartup.local")
    m.set_content(body)
    with smtplib.SMTP("pixel-mail", 3025, timeout=10) as s:
        s.send_message(m)
    count += 1
print("seeded", count)
'''

if __name__ == "__main__":
    print(SEED)
