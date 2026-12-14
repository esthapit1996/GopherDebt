package santa

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	"html"
	htmltemplate "html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"
	"unicode/utf8"
)

// The email every year starts with: what the app sent before the texts became editable.
// Placeholders: {name} (the giver), {recipient}, {year}, {budget}, {wishlist} (the link).
const (
	DefaultSubject = "Secret Santa 🎅🏻✨"
	DefaultMessage = "Dear {name}, your chosen person for secret santa this year is... {recipient}!"
	DefaultRules   = "{budget}€ limit per person (the gift can also cost less… even 1€, it doesn't have to be {budget}€. But not more)\n" +
		"1 gift for 1 person (if the gift has 2 parts, just pack them in 1 box together)\n" +
		"You can create a wishlist here so others can get ideas for what to buy you! 🎄🎁 {wishlist}"
	// The Christmas meme every Secret Santa email ends with (a tradition, kept from the old script)
	DefaultMemeURL = "https://static.boredpanda.com/blog/wp-content/uploads/2018/11/christmas-memes-fb17.png"
)

// Limits on the editable texts
const (
	SubjectMax = 150
	MessageMax = 2000
	RulesMax   = 2000
	URLMax     = 500
)

// Letter is one participant's email: who they give to, plus the year's texts
type Letter struct {
	Year         int
	GiverName    string
	GiverEmail   string
	ReceiverName string
	Budget       int
	WishlistURL  string
	Subject      string
	Message      string
	Rules        string // one rule per line
	MemeURL      string // empty: no image
	// Test letters go to the organizer instead, with a made-up pair and a banner saying so
	Test bool
}

// IsWebURL reports whether s is an absolute http(s) link
func IsWebURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != ""
}

// CheckContent validates a year's editable texts; the error is shown to the organizer as is
func CheckContent(subject, message, rules, meme_url string) error {
	switch {
	case strings.TrimSpace(subject) == "":
		return errors.New("The subject can't be empty")
	case utf8.RuneCountInString(subject) > SubjectMax:
		return fmt.Errorf("The subject can have at most %d characters", SubjectMax)
	case strings.ContainsAny(subject, "\r\n"):
		return errors.New("The subject must be one line")
	case !strings.Contains(message, "{recipient}"):
		return errors.New("The message must contain {recipient}, or nobody learns who they give to")
	case utf8.RuneCountInString(message) > MessageMax:
		return fmt.Errorf("The message can have at most %d characters", MessageMax)
	case utf8.RuneCountInString(rules) > RulesMax:
		return fmt.Errorf("The rules can have at most %d characters", RulesMax)
	case len(meme_url) > URLMax || (meme_url != "" && !IsWebURL(meme_url)):
		return errors.New("The meme link must start with https://")
	}
	return nil
}

// escape makes typed text safe in HTML body text. Quotes needn't be escaped outside attributes, and
// leaving them keeps the default letter exactly what was sent before (testdata/letter_*.html).
var escape = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace

var placeholder = regexp.MustCompile(`\{(name|recipient|year|budget|wishlist)\}`)

// fill replaces the placeholders in s. For HTML, the typed text is escaped (line breaks kept), the
// names are bold italic as they always were, and {wishlist} becomes the "Link to Wishlist" link.
func (l Letter) fill(s string, as_html bool) string {
	literal := func(t string) string {
		if !as_html {
			return t
		}
		return strings.ReplaceAll(escape(t), "\n", "<br>\n")
	}
	value := func(key string) string {
		switch key {
		case "name", "recipient":
			v := l.GiverName
			if key == "recipient" {
				v = l.ReceiverName
			}
			if as_html {
				return "<b><i>" + escape(v) + "</i></b>"
			}
			return v
		case "year":
			return strconv.Itoa(l.Year)
		case "budget":
			return strconv.Itoa(l.Budget)
		default: // wishlist
			if !l.hasWishlist() {
				return ""
			}
			if as_html {
				return `<a href="` + html.EscapeString(l.WishlistURL) + `">Link to Wishlist</a>`
			}
			return l.WishlistURL
		}
	}
	var out strings.Builder
	last := 0
	for _, m := range placeholder.FindAllStringSubmatchIndex(s, -1) {
		out.WriteString(literal(s[last:m[0]]))
		out.WriteString(value(s[m[2]:m[3]]))
		last = m[1]
	}
	out.WriteString(literal(s[last:]))
	return out.String()
}

func (l Letter) hasWishlist() bool {
	return l.WishlistURL != "" && IsWebURL(l.WishlistURL)
}

// rules gives one entry per non-blank line. A line with {wishlist} is left out when there's no link.
func (l Letter) rules(as_html bool) []string {
	lines := []string{}
	for _, line := range strings.Split(l.Rules, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || (strings.Contains(line, "{wishlist}") && !l.hasWishlist()) {
			continue
		}
		lines = append(lines, l.fill(line, as_html))
	}
	return lines
}

// FullSubject is the subject line as sent, with [TEST] in front for test letters
func (l Letter) FullSubject() string {
	subject := strings.Join(strings.Fields(l.fill(l.Subject, false)), " ")
	if l.Test {
		return "[TEST] " + subject
	}
	return subject
}

type colored_char struct {
	Char  string
	Color string
}

// Title spells "SECRET SANTA <year>" with each word's letters alternating green and red
func (l Letter) Title() [][]colored_char {
	return title(l.Year)
}

func title(year int) [][]colored_char {
	words := [][]colored_char{}
	for _, word := range strings.Fields(fmt.Sprintf("SECRET SANTA %d", year)) {
		chars := []colored_char{}
		for i, r := range word {
			color := "green"
			if i%2 == 1 {
				color = "red"
			}
			chars = append(chars, colored_char{string(r), color})
		}
		words = append(words, chars)
	}
	return words
}

type letter_view struct {
	Letter
	MessageHTML htmltemplate.HTML
	RulesHTML   []htmltemplate.HTML
	MessageText string
	RulesText   []string
	Meme        string
}

var html_letter = htmltemplate.Must(htmltemplate.New("html").Parse(`<!DOCTYPE html>
<html>
<body>
<table width="100%" border="0" cellspacing="0" cellpadding="0">
<tr>
<td style="text-align: center; font-size: 16px;">
{{if .Test}}<p style="background: #fff3cd; padding: 8px;">🧪 TEST EMAIL: made-up pair, not the real draw. The real email goes to {{.GiverName}} ({{.GiverEmail}}).</p>{{end}}
<p style="font-size: 20px;"><b>{{range $i, $word := .Title}}{{if $i}} {{end}}{{range $word}}<span style="color: {{.Color}};">{{.Char}}</span>{{end}}{{end}}</b></p>
{{.MessageHTML}}<br><br>
{{if .RulesHTML}}<u>Rules</u>:<br><br>
{{range .RulesHTML}}- {{.}}<br>
{{end}}{{end}}<br>
{{if .Meme}}<img src="{{.Meme}}" width="300" height="158" alt="Christmas meme"><br>
{{end}}</td>
</tr>
</table>
</body>
</html>
`))

var text_letter = texttemplate.Must(texttemplate.New("text").Parse(
	`{{if .Test}}TEST EMAIL: made-up pair, not the real draw. The real email goes to {{.GiverName}} ({{.GiverEmail}}).

{{end}}SECRET SANTA {{.Year}}

{{.MessageText}}
{{if .RulesText}}
Rules:
{{range .RulesText}}- {{.}}
{{end}}{{end}}`))

// Render returns the letter's plain-text and HTML bodies
func (l Letter) Render() (text, html_body string, err error) {
	view := letter_view{Letter: l, MessageText: l.fill(l.Message, false), RulesText: l.rules(false)}
	view.MessageHTML = htmltemplate.HTML(l.fill(l.Message, true))
	for _, rule := range l.rules(true) {
		view.RulesHTML = append(view.RulesHTML, htmltemplate.HTML(rule))
	}
	if IsWebURL(l.MemeURL) {
		view.Meme = l.MemeURL
	}
	var t, h bytes.Buffer
	if err := text_letter.Execute(&t, view); err != nil {
		return "", "", err
	}
	if err := html_letter.Execute(&h, view); err != nil {
		return "", "", err
	}
	return t.String(), h.String(), nil
}

// Sender delivers one letter, or one address-check notice. Mailer is the real one; tests use a fake.
type Sender interface {
	Send(to string, l Letter) error
	SendNotice(to string, n Notice) error
	From() string // the sending address
	Check() error // logs in without sending, so a wrong password shows before anything is drawn
}

// Mailer sends over SMTP with implicit TLS (Gmail: smtp.gmail.com:465, with an app password)
type Mailer struct {
	Addr     string
	User     string
	Password string
}

const default_smtp_addr = "smtp.gmail.com:465"

// MailerFromEnv reads SANTA_SMTP_USER and SANTA_SMTP_PASSWORD (SANTA_SMTP_ADDR is optional).
// Returns nil when either is missing: then nothing can be sent.
func MailerFromEnv() *Mailer {
	user := strings.TrimSpace(os.Getenv("SANTA_SMTP_USER"))
	password := os.Getenv("SANTA_SMTP_PASSWORD")
	if user == "" || password == "" {
		return nil
	}
	addr := strings.TrimSpace(os.Getenv("SANTA_SMTP_ADDR"))
	if addr == "" {
		addr = default_smtp_addr
	}
	return &Mailer{Addr: addr, User: user, Password: password}
}

const smtp_timeout = 30 * time.Second

func (m *Mailer) From() string {
	return m.User
}

// connect opens a logged-in SMTP session; the caller closes it
func (m *Mailer) connect() (*smtp.Client, error) {
	host, _, err := net.SplitHostPort(m.Addr)
	if err != nil {
		return nil, err
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: smtp_timeout}, "tcp", m.Addr, &tls.Config{ServerName: host})
	if err != nil {
		return nil, err
	}
	if err := conn.SetDeadline(time.Now().Add(smtp_timeout)); err != nil {
		conn.Close()
		return nil, err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return nil, err
	}
	if err := client.Auth(smtp.PlainAuth("", m.User, m.Password, host)); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

// Check logs in and out again, sending nothing
func (m *Mailer) Check() error {
	client, err := m.connect()
	if err != nil {
		return err
	}
	defer client.Close()
	return client.Quit()
}

func (m *Mailer) Send(to string, l Letter) error {
	text, html, err := l.Render()
	if err != nil {
		return err
	}
	return m.deliver(to, l.FullSubject(), text, html)
}

func (m *Mailer) SendNotice(to string, n Notice) error {
	text, html, err := n.Render()
	if err != nil {
		return err
	}
	return m.deliver(to, n.Subject(), text, html)
}

// deliver sends one email with a plain-text and an HTML body
func (m *Mailer) deliver(to, subject, text, html string) error {
	msg, err := buildMessage(m.User, to, subject, text, html)
	if err != nil {
		return err
	}
	client, err := m.connect()
	if err != nil {
		return err
	}
	defer client.Close()
	if err := client.Mail(m.User); err != nil {
		return err
	}
	if err := client.Rcpt(to); err != nil {
		return err
	}
	w, err := client.Data()
	if err != nil {
		return err
	}
	if _, err := w.Write(msg); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return client.Quit()
}

// FromHeader is how the sender shows in the inbox: Secret Santa <address>
func FromHeader(address string) string {
	return (&mail.Address{Name: "Secret Santa", Address: address}).String()
}

// buildMessage makes a multipart/alternative email (plain text + HTML) from → to
func buildMessage(from, to, subject, text, html string) ([]byte, error) {
	to_addr, err := mail.ParseAddress(to)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(from, "\r\n") {
		return nil, errors.New("invalid sender")
	}

	var body bytes.Buffer
	parts := multipart.NewWriter(&body)
	for _, part := range []struct{ content_type, content string }{
		{"text/plain; charset=utf-8", text},
		{"text/html; charset=utf-8", html},
	} {
		w, err := parts.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {part.content_type},
			"Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return nil, err
		}
		qp := quotedprintable.NewWriter(w)
		if _, err := qp.Write([]byte(part.content)); err != nil {
			return nil, err
		}
		if err := qp.Close(); err != nil {
			return nil, err
		}
	}
	if err := parts.Close(); err != nil {
		return nil, err
	}

	var msg bytes.Buffer
	fmt.Fprintf(&msg, "From: %s\r\n", FromHeader(from))
	fmt.Fprintf(&msg, "To: %s\r\n", (&mail.Address{Address: to_addr.Address}).String())
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", strings.Join(strings.Fields(subject), " ")))
	fmt.Fprintf(&msg, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&msg, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&msg, "Content-Type: multipart/alternative; boundary=%s\r\n", strconv.Quote(parts.Boundary()))
	fmt.Fprintf(&msg, "\r\n")
	msg.Write(body.Bytes())
	return msg.Bytes(), nil
}
