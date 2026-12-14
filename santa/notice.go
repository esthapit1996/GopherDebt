package santa

import (
	"bytes"
	"fmt"
	htmltemplate "html/template"
	texttemplate "text/template"
)

// Notice is the short email "Check addresses" sends before the draw. It names nobody, so it gives
// nothing away, but an address that doesn't exist bounces it back to the sending account's inbox
// (see Bounces), before the real letters go out.
type Notice struct {
	Year int
	Name string // who it goes to
}

func (n Notice) Subject() string {
	return fmt.Sprintf("You're in Secret Santa %d 🎅🏻✨", n.Year)
}

func (n Notice) Title() [][]colored_char {
	return title(n.Year)
}

var html_notice = htmltemplate.Must(htmltemplate.New("html").Parse(`<!DOCTYPE html>
<html>
<body>
<table width="100%" border="0" cellspacing="0" cellpadding="0">
<tr>
<td style="text-align: center; font-size: 16px;">
<p style="font-size: 20px;"><b>{{range $i, $word := .Title}}{{if $i}} {{end}}{{range $word}}<span style="color: {{.Color}};">{{.Char}}</span>{{end}}{{end}}</b></p>
Hi <b><i>{{.Name}}</i></b>!<br><br>
You're in Secret Santa {{.Year}} 🎄 Who you give to comes in a separate email soon.<br><br>
Nothing to do for now: this email just makes sure your address works.<br>
</td>
</tr>
</table>
</body>
</html>
`))

var text_notice = texttemplate.Must(texttemplate.New("text").Parse(`SECRET SANTA {{.Year}}

Hi {{.Name}}!

You're in Secret Santa {{.Year}} 🎄 Who you give to comes in a separate email soon.

Nothing to do for now: this email just makes sure your address works.
`))

// Render returns the notice's plain-text and HTML bodies
func (n Notice) Render() (text, html_body string, err error) {
	var t, h bytes.Buffer
	if err := text_notice.Execute(&t, n); err != nil {
		return "", "", err
	}
	if err := html_notice.Execute(&h, n); err != nil {
		return "", "", err
	}
	return t.String(), h.String(), nil
}
