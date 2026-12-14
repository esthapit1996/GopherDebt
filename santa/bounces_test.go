package santa

import (
	"strings"
	"testing"
)

// Shaped like Gmail's "Address not found": a multipart/report with a delivery-status part
const gmail_bounce = "From: Mail Delivery Subsystem <mailer-daemon@googlemail.com>\r\n" +
	"To: santa@example.com\r\n" +
	"X-Failed-Recipients: marsiha@example.com\r\n" +
	"Subject: Delivery Status Notification (Failure)\r\n" +
	"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b1\"\r\n" +
	"\r\n" +
	"--b1\r\nContent-Type: text/plain; charset=\"UTF-8\"\r\n\r\n" +
	"Address not found\r\nYour message wasn't delivered to marsiha@example.com.\r\n" +
	"--b1\r\nContent-Type: message/delivery-status\r\n\r\n" +
	"Reporting-MTA: dns; googlemail.com\r\n\r\n" +
	"Final-Recipient: rfc822; marsiha@example.com\r\n" +
	"Action: failed\r\n" +
	"Status: 5.1.1\r\n" +
	"Diagnostic-Code: smtp; 550-5.1.1 The email account that you tried to reach does not exist.\r\n" +
	"   Please try double-checking the recipient's email address.\r\n" +
	"\r\n" +
	"--b1\r\nContent-Type: text/rfc822-headers\r\n\r\n" +
	"From: \"Secret Santa\" <santa@example.com>\r\nTo: <marsiha@example.com>\r\nSubject: You're in Secret Santa 2027\r\n" +
	"--b1--\r\n"

// Two recipients in one report: one failed, one only delayed
const mixed_bounce = "From: MAILER-DAEMON@example.net\r\nSubject: Undelivered Mail\r\n" +
	"Content-Type: multipart/report; report-type=delivery-status; boundary=\"b2\"\r\n\r\n" +
	"--b2\r\nContent-Type: message/delivery-status\r\n\r\n" +
	"Final-Recipient: RFC822; <Julia@Example.net>\r\nAction: delayed\r\nStatus: 4.4.1\r\n\r\n" +
	"Final-Recipient: rfc822;amr@example.net\r\nAction: failed\r\nStatus: 5.2.1\r\n\r\n" +
	"--b2--\r\n"

// No report at all, only the header Gmail adds
const header_bounce = "From: postmaster@example.org\r\n" +
	"X-Failed-Recipients: Basant@example.org, nobody@example.org\r\n" +
	"Subject: Mail delivery failed\r\n\r\nSorry.\r\n"

func TestParseBounce(t *testing.T) {
	got := ParseBounce([]byte(gmail_bounce))
	if len(got) != 1 || got[0].Email != "marsiha@example.com" {
		t.Fatalf("gmail bounce = %+v", got)
	}
	if want := "550-5.1.1 The email account that you tried to reach does not exist. Please try double-checking the recipient's email address."; got[0].Reason != want {
		t.Errorf("reason = %q, want %q", got[0].Reason, want)
	}

	got = ParseBounce([]byte(mixed_bounce))
	if len(got) != 1 || got[0].Email != "amr@example.net" || got[0].Reason != "Status 5.2.1" {
		t.Errorf("mixed bounce = %+v, want only amr (the delay doesn't count)", got)
	}

	got = ParseBounce([]byte(header_bounce))
	if len(got) != 2 || got[0].Email != "basant@example.org" || got[1].Email != "nobody@example.org" || got[0].Reason != "Mail delivery failed" {
		t.Errorf("header bounce = %+v", got)
	}

	if got := ParseBounce([]byte("From: friend@example.com\r\nSubject: hi\r\n\r\nFinal-Recipient is just a word here.\r\n")); len(got) != 0 {
		t.Errorf("ordinary email = %+v", got)
	}
	if long := shortReason(strings.Repeat("x", 400)); len([]rune(long)) != reason_max {
		t.Errorf("reason not cut to %d: %d", reason_max, len([]rune(long)))
	}
}

// The check notice names only its own recipient, never anyone they give to
func TestNotice(t *testing.T) {
	n := Notice{Year: 2027, Name: "Marisha <b>"}
	text, html, err := n.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(text, "Hi Marisha <b>!") || !strings.Contains(text, "Secret Santa 2027") {
		t.Errorf("text = %q", text)
	}
	if !strings.Contains(html, "Marisha &lt;b&gt;") || strings.Contains(html, "Marisha <b>") {
		t.Errorf("name not escaped in HTML: %q", html)
	}
	if n.Subject() != "You're in Secret Santa 2027 🎅🏻✨" {
		t.Errorf("subject = %q", n.Subject())
	}
}

func TestEmailDomain(t *testing.T) {
	for email, want := range map[string]string{"a@Gmail.COM": "gmail.com", "a@b@yandex.ru": "yandex.ru", "nope": ""} {
		if got := EmailDomain(email); got != want {
			t.Errorf("EmailDomain(%q) = %q, want %q", email, got, want)
		}
	}
}

func TestLikelyTypo(t *testing.T) {
	for domain, want := range map[string]string{
		"gmial.com": "gmail.com", "gmail.co": "gmail.com", "gmai.com": "gmail.com", "Gmaill.com": "gmail.com",
		"yandx.ru": "yandex.ru", "yandex.ri": "yandex.ru", "outlok.com": "outlook.com",
		"gmail.com": "", "yandex.ru": "", "yandex.com": "", "gmx.de": "", "gmx.net": "",
		"example.com": "", "mail.ru": "", "smith-family.de": "",
	} {
		if got := LikelyTypo(domain); got != want {
			t.Errorf("LikelyTypo(%q) = %q, want %q", domain, got, want)
		}
	}
}
