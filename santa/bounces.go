package santa

import (
	"bytes"
	"crypto/tls"
	"mime"
	"net"
	"net/mail"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/emersion/go-imap"
	"github.com/emersion/go-imap/client"
)

// How long after its notice an address counts as working when no bounce came back. Gmail and most
// servers bounce within seconds.
const CheckWait = 2 * time.Minute

// How long a check holds: an address checked longer ago is checked again
const CheckValidFor = 60 * 24 * time.Hour

// Bounce is an address a mail server refused, read from a bounce in the sending account's inbox
type Bounce struct {
	Email  string    // lowercase
	At     time.Time // when the bounce arrived
	Reason string    // the server's answer, e.g. "550 5.1.1 The email account that you tried to reach does not exist"
}

// BounceReader lists the bounces that arrived since a time. Inbox is the real one; tests use a fake.
type BounceReader interface {
	Bounces(since time.Time) ([]Bounce, error)
}

// Inbox reads bounces over IMAP with implicit TLS (Gmail: imap.gmail.com:993), with the same login
// as Mailer. It only reads: nothing is marked as read, moved or deleted.
type Inbox struct {
	Addr     string
	User     string
	Password string
}

const default_imap_addr = "imap.gmail.com:993"

// InboxFromEnv reads SANTA_SMTP_USER and SANTA_SMTP_PASSWORD (SANTA_IMAP_ADDR is optional).
// Returns nil when either is missing.
func InboxFromEnv() *Inbox {
	m := MailerFromEnv()
	if m == nil {
		return nil
	}
	addr := strings.TrimSpace(os.Getenv("SANTA_IMAP_ADDR"))
	if addr == "" {
		addr = default_imap_addr
	}
	return &Inbox{Addr: addr, User: m.User, Password: m.Password}
}

const imap_timeout = 30 * time.Second

// most_bounces bounds one read; a bounce is a few dozen KB
const most_bounces = 200

func (in *Inbox) Bounces(since time.Time) ([]Bounce, error) {
	host, _, err := net.SplitHostPort(in.Addr)
	if err != nil {
		return nil, err
	}
	c, err := client.DialWithDialerTLS(&net.Dialer{Timeout: imap_timeout}, in.Addr, &tls.Config{ServerName: host})
	if err != nil {
		return nil, err
	}
	defer c.Logout()
	c.Timeout = imap_timeout
	if err := c.Login(in.User, in.Password); err != nil {
		return nil, err
	}
	if _, err := c.Select("INBOX", true); err != nil {
		return nil, err
	}
	// SINCE counts whole days, so the exact time is checked on each message below
	from := func(who string) *imap.SearchCriteria {
		criteria := imap.NewSearchCriteria()
		criteria.Header.Add("From", who)
		return criteria
	}
	criteria := imap.NewSearchCriteria()
	criteria.Since = since.Add(-24 * time.Hour)
	criteria.Or = [][2]*imap.SearchCriteria{{from("mailer-daemon"), from("postmaster")}}
	uids, err := c.UidSearch(criteria)
	if err != nil || len(uids) == 0 {
		return nil, err
	}
	if len(uids) > most_bounces {
		uids = uids[len(uids)-most_bounces:]
	}
	set := new(imap.SeqSet)
	set.AddNum(uids...)
	section := &imap.BodySectionName{Peek: true}
	messages := make(chan *imap.Message, 10)
	done := make(chan error, 1)
	go func() {
		done <- c.UidFetch(set, []imap.FetchItem{imap.FetchInternalDate, section.FetchItem()}, messages)
	}()
	bounces := []Bounce{}
	for msg := range messages {
		body := msg.GetBody(section)
		if body == nil || msg.InternalDate.Before(since) {
			continue
		}
		var raw bytes.Buffer
		if _, err := raw.ReadFrom(body); err != nil {
			continue
		}
		for _, b := range ParseBounce(raw.Bytes()) {
			b.At = msg.InternalDate
			bounces = append(bounces, b)
		}
	}
	if err := <-done; err != nil {
		return nil, err
	}
	return bounces, nil
}

var (
	dsn_recipient  = regexp.MustCompile(`(?im)^Final-Recipient:\s*rfc822\s*;\s*<?([^\s<>]+@[^\s<>]+)>?\s*$`)
	dsn_action     = regexp.MustCompile(`(?im)^Action:\s*([a-z]+)`)
	dsn_diagnostic = regexp.MustCompile(`(?im)^Diagnostic-Code:\s*(?:smtp\s*;\s*)?(.+(?:\r?\n[ \t]+.+)*)`)
	dsn_status     = regexp.MustCompile(`(?im)^Status:\s*([0-9.]+)`)
)

const reason_max = 300

// ParseBounce returns the addresses a bounce says failed for good. It reads the delivery-status
// report (RFC 3464): each Final-Recipient whose Action is "failed"; delays don't count. Without a
// report it falls back to the X-Failed-Recipients header Gmail adds.
func ParseBounce(raw []byte) []Bounce {
	text := string(raw)
	bounces := []Bounce{}
	found := dsn_recipient.FindAllStringSubmatchIndex(text, -1)
	for i, m := range found {
		end := len(text)
		if i+1 < len(found) {
			end = found[i+1][0]
		}
		block := text[m[1]:end]
		action := dsn_action.FindStringSubmatch(block)
		if action == nil || !strings.EqualFold(action[1], "failed") {
			continue
		}
		reason := ""
		if d := dsn_diagnostic.FindStringSubmatch(block); d != nil {
			reason = d[1]
		} else if s := dsn_status.FindStringSubmatch(block); s != nil {
			reason = "Status " + s[1]
		}
		bounces = append(bounces, Bounce{Email: strings.ToLower(text[m[2]:m[3]]), Reason: shortReason(reason)})
	}
	if len(found) > 0 {
		return bounces
	}
	msg, err := mail.ReadMessage(bytes.NewReader(raw))
	if err != nil {
		return bounces
	}
	subject, _ := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	for _, address := range strings.Split(msg.Header.Get("X-Failed-Recipients"), ",") {
		if address = strings.ToLower(strings.TrimSpace(address)); address != "" {
			bounces = append(bounces, Bounce{Email: address, Reason: shortReason(subject)})
		}
	}
	return bounces
}

// shortReason makes a server's answer one line of at most reason_max characters
func shortReason(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > reason_max {
		s = string(r[:reason_max-1]) + "…"
	}
	return s
}
