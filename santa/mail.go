package santa

import (
	"bytes"
	"crypto/tls"
	"errors"
	"fmt"
	htmltemplate "html/template"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	"net/mail"
	"net/smtp"
	"net/textproto"
	"os"
	"strconv"
	"strings"
	texttemplate "text/template"
	"time"
)

// Letter is one participant's email: who they give to, plus the year's rules
type Letter struct {
	Year         int
	GiverName    string
	GiverEmail   string
	ReceiverName string
	Budget       int
	WishlistURL  string
	// Test letters go to the organizer instead, with a made-up pair and a banner saying so
	Test bool
}

func (l Letter) MemeURL() string {
	return MemeURL
}

func (l Letter) Subject() string {
	if l.Test {
		return "[TEST] Secret Santa 🎅🏻✨"
	}
	return "Secret Santa 🎅🏻✨"
}

type colored_char struct {
	Char  string
	Color string
}

// Title spells "SECRET SANTA <year>" with each word's letters alternating green and red
func (l Letter) Title() [][]colored_char {
	words := [][]colored_char{}
	for _, word := range strings.Fields(fmt.Sprintf("SECRET SANTA %d", l.Year)) {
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

// MemeURL is the Christmas meme every Secret Santa email ends with (a tradition, kept from the old script)
const MemeURL = "https://static.boredpanda.com/blog/wp-content/uploads/2018/11/christmas-memes-fb17.png"

var html_letter = htmltemplate.Must(htmltemplate.New("html").Parse(`<!DOCTYPE html>
<html>
<body>
<table width="100%" border="0" cellspacing="0" cellpadding="0">
<tr>
<td style="text-align: center; font-size: 16px;">
{{if .Test}}<p style="background: #fff3cd; padding: 8px;">🧪 TEST EMAIL: made-up pair, not the real draw. The real email goes to {{.GiverName}} ({{.GiverEmail}}).</p>{{end}}
<p style="font-size: 20px;"><b>{{range $i, $word := .Title}}{{if $i}} {{end}}{{range $word}}<span style="color: {{.Color}};">{{.Char}}</span>{{end}}{{end}}</b></p>
Dear <b><i>{{.GiverName}}</i></b>, your chosen person for secret santa this year is... <b><i>{{.ReceiverName}}</i></b>!<br><br>
<u>Rules</u>:<br><br>
- {{.Budget}}€ limit per person (the gift can also cost less… even 1€, it doesn't have to be {{.Budget}}€. But not more)<br>
- 1 gift for 1 person (if the gift has 2 parts, just pack them in 1 box together)<br>
{{if .WishlistURL}}- You can create a wishlist here so others can get ideas for what to buy you! 🎄🎁 <a href="{{.WishlistURL}}">Link to Wishlist</a><br>{{end}}
<br>
<img src="{{.MemeURL}}" width="300" height="158" alt="Christmas meme"><br>
</td>
</tr>
</table>
</body>
</html>
`))

var text_letter = texttemplate.Must(texttemplate.New("text").Parse(
	`{{if .Test}}TEST EMAIL: made-up pair, not the real draw. The real email goes to {{.GiverName}} ({{.GiverEmail}}).

{{end}}SECRET SANTA {{.Year}}

Dear {{.GiverName}}, your chosen person for secret santa this year is... {{.ReceiverName}}!

Rules:
- {{.Budget}}€ limit per person (the gift can also cost less… even 1€, it doesn't have to be {{.Budget}}€. But not more)
- 1 gift for 1 person (if the gift has 2 parts, just pack them in 1 box together)
{{if .WishlistURL}}- You can create a wishlist here so others can get ideas for what to buy you! {{.WishlistURL}}
{{end}}`))

// Render returns the letter's plain-text and HTML bodies
func (l Letter) Render() (text, html string, err error) {
	var t, h bytes.Buffer
	if err := text_letter.Execute(&t, l); err != nil {
		return "", "", err
	}
	if err := html_letter.Execute(&h, l); err != nil {
		return "", "", err
	}
	return t.String(), h.String(), nil
}

// Sender delivers one letter. Mailer is the real one; tests use a fake.
type Sender interface {
	Send(to string, l Letter) error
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

func (m *Mailer) Send(to string, l Letter) error {
	msg, err := buildMessage(m.User, to, l)
	if err != nil {
		return err
	}
	host, _, err := net.SplitHostPort(m.Addr)
	if err != nil {
		return err
	}
	conn, err := tls.DialWithDialer(&net.Dialer{Timeout: smtp_timeout}, "tcp", m.Addr, &tls.Config{ServerName: host})
	if err != nil {
		return err
	}
	if err := conn.SetDeadline(time.Now().Add(smtp_timeout)); err != nil {
		conn.Close()
		return err
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		conn.Close()
		return err
	}
	defer client.Close()
	if err := client.Auth(smtp.PlainAuth("", m.User, m.Password, host)); err != nil {
		return err
	}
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

// buildMessage makes a multipart/alternative email (plain text + HTML) from → to
func buildMessage(from, to string, l Letter) ([]byte, error) {
	to_addr, err := mail.ParseAddress(to)
	if err != nil {
		return nil, err
	}
	if strings.ContainsAny(from, "\r\n") {
		return nil, errors.New("invalid sender")
	}
	text, html, err := l.Render()
	if err != nil {
		return nil, err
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
	sender := mail.Address{Name: "Secret Santa", Address: from}
	fmt.Fprintf(&msg, "From: %s\r\n", sender.String())
	fmt.Fprintf(&msg, "To: %s\r\n", (&mail.Address{Address: to_addr.Address}).String())
	fmt.Fprintf(&msg, "Subject: %s\r\n", mime.QEncoding.Encode("utf-8", l.Subject()))
	fmt.Fprintf(&msg, "Date: %s\r\n", time.Now().Format(time.RFC1123Z))
	fmt.Fprintf(&msg, "MIME-Version: 1.0\r\n")
	fmt.Fprintf(&msg, "Content-Type: multipart/alternative; boundary=%s\r\n", strconv.Quote(parts.Boundary()))
	fmt.Fprintf(&msg, "\r\n")
	msg.Write(body.Bytes())
	return msg.Bytes(), nil
}
