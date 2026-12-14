package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gopherdebt/models"
	"gopherdebt/santa"
)

// nil DB: everything here must be rejected before the database is touched
func santaRouter(record bool) *gin.Engine {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	h := &SantaHandler{}
	r.POST("/bind", func(c *gin.Context) {
		if req, ok := bindSantaEvent(c, record); ok {
			c.JSON(http.StatusOK, req)
		}
	})
	r.POST("/preview", h.Preview)
	r.POST("/events/:id/send", h.Send)
	r.POST("/events/:id/test-send", h.TestSend)
	r.POST("/events/:id/participants/:participantId/resend", h.Resend)
	return r
}

func santaPost(r *gin.Engine, path, body string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	req, _ := http.NewRequest("POST", path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(w, req)
	return w
}

const santaFour = `[{"name":"Evan","email":"evan@example.com","gives_to":"marisha@example.com"},
	{"name":"Marisha","email":"marisha@example.com","gives_to":"katya@example.com"},
	{"name":"Katya","email":"katya@example.com","gives_to":"julia@example.com"},
	{"name":"Julia","email":"julia@example.com","gives_to":"evan@example.com"}]`

func santaBody(participants, extra string) string {
	return `{"year":2027,"budget":30,` + extra + `"participants":` + participants + `}`
}

func TestBindSantaEvent(t *testing.T) {
	cases := []struct {
		name   string
		body   string
		record bool
		want   int
	}{
		{"ok", santaBody(santaFour, ""), false, 200},
		{"ok wishlist", santaBody(santaFour, `"wishlist_url":" https://wishlist.com/x ",`), false, 200},
		{"bad wishlist", santaBody(santaFour, `"wishlist_url":"javascript:alert(1)",`), false, 400},
		{"too few", santaBody(`[{"name":"A","email":"a@example.com"},{"name":"B","email":"b@example.com"}]`, ""), false, 400},
		{"blank name", santaBody(`[{"name":" ","email":"a@example.com"},{"name":"B","email":"b@example.com"},{"name":"C","email":"c@example.com"}]`, ""), false, 400},
		{"bad email", santaBody(`[{"name":"A","email":"nope"},{"name":"B","email":"b@example.com"},{"name":"C","email":"c@example.com"}]`, ""), false, 400},
		{"same email", santaBody(`[{"name":"A","email":"a@example.com"},{"name":"B","email":"A@example.com"},{"name":"C","email":"c@example.com"}]`, ""), false, 400},
		{"no budget", `{"year":2027,"participants":` + santaFour + `}`, false, 400},
		{"own texts", santaBody(santaFour, `"subject":"Hi","message":"You give to {recipient}","rules":"","meme_url":"",`), false, 200},
		{"no recipient in message", santaBody(santaFour, `"message":"Dear {name}",`), false, 400},
		{"two-line subject", santaBody(santaFour, `"subject":"a\r\nBcc: x@example.com",`), false, 400},
		{"bad meme", santaBody(santaFour, `"meme_url":"javascript:alert(1)",`), false, 400},
		{"record ok", santaBody(santaFour, ""), true, 200},
		{"record to self", santaBody(strings.Replace(santaFour, `"gives_to":"marisha@example.com"`, `"gives_to":"evan@example.com"`, 1), ""), true, 400},
		{"record twice", santaBody(strings.Replace(santaFour, `"gives_to":"katya@example.com"`, `"gives_to":"julia@example.com"`, 1), ""), true, 400},
		{"record outsider", santaBody(strings.Replace(santaFour, `"gives_to":"katya@example.com"`, `"gives_to":"x@example.com"`, 1), ""), true, 400},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if w := santaPost(santaRouter(tc.record), "/bind", tc.body); w.Code != tc.want {
				t.Errorf("got %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
}

// Without SMTP settings nothing is drawn or sent
func TestSantaSendNeedsMailer(t *testing.T) {
	r := santaRouter(false)
	for _, path := range []string{"/events/1/send", "/events/1/test-send", "/events/1/participants/1/resend"} {
		if w := santaPost(r, path, ""); w.Code != http.StatusServiceUnavailable {
			t.Errorf("%s: got %d, want 503", path, w.Code)
		}
	}
}

// Each organizer sees only their own receiver
func TestWithMyRecipient(t *testing.T) {
	one, two, three := 1, 2, 3
	event := func() *models.SantaEvent {
		return &models.SantaEvent{Participants: []models.SantaParticipant{
			{ID: 1, Name: "Evan", Email: "evan@example.com", ReceiverID: &two},
			{ID: 2, Name: "Marisha", Email: "marisha@example.com", ReceiverID: &three},
			{ID: 3, Name: "Katya", Email: "katya@example.com", ReceiverID: &one},
		}}
	}
	if got := withMyRecipient(event(), "Evan@Example.com").MyRecipient; got != "Marisha" {
		t.Errorf("Evan's recipient = %q, want Marisha", got)
	}
	if got := withMyRecipient(event(), "katya@example.com").MyRecipient; got != "Evan" {
		t.Errorf("Katya's recipient = %q, want Evan", got)
	}
	if got := withMyRecipient(event(), "someone@example.com").MyRecipient; got != "" {
		t.Errorf("non-participant sees %q", got)
	}
}

// Texts left out get the defaults; given ones are trimmed with Windows line breaks made plain
func TestBindSantaEventTexts(t *testing.T) {
	w := santaPost(santaRouter(false), "/bind", santaBody(santaFour, `"message":"  Hi\r\nyou give to {recipient}  ",`))
	var req models.SantaEventRequest
	if err := json.Unmarshal(w.Body.Bytes(), &req); err != nil || w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	if *req.Message != "Hi\nyou give to {recipient}" || *req.Subject != santa.DefaultSubject ||
		*req.Rules != santa.DefaultRules || *req.MemeURL != santa.DefaultMemeURL {
		t.Errorf("texts = %q %q %q %q", *req.Subject, *req.Message, *req.Rules, *req.MemeURL)
	}
}

// The preview is the letter Send would send, with nothing drawn or saved (no DB here)
func TestSantaPreview(t *testing.T) {
	body := `{"year":2027,"budget":30,"wishlist_url":"https://wishlist.com/x","giver_name":"Evan","giver_email":"evan@example.com",
		"recipient_name":"Marisha","subject":"` + santa.DefaultSubject + `","message":"Dear {name}, you give to {recipient}!",
		"rules":"Max {budget}€","meme_url":"` + santa.DefaultMemeURL + `"}`
	w := santaPost(santaRouter(false), "/preview", body)
	if w.Code != 200 {
		t.Fatalf("%d %s", w.Code, w.Body.String())
	}
	var res struct{ Data models.SantaPreview }
	if err := json.Unmarshal(w.Body.Bytes(), &res); err != nil {
		t.Fatal(err)
	}
	p := res.Data
	if p.To != "evan@example.com" || p.Subject != santa.DefaultSubject || !strings.Contains(p.From, "isn't set up") {
		t.Errorf("headers = %+v", p)
	}
	for _, want := range []string{"Dear <b><i>Evan</i></b>, you give to <b><i>Marisha</i></b>!", "- Max 30€<br>", santa.DefaultMemeURL} {
		if !strings.Contains(p.HTML, want) {
			t.Errorf("preview HTML lacks %q", want)
		}
	}
	if !strings.Contains(p.Text, "Dear Evan, you give to Marisha!") {
		t.Errorf("preview text = %q", p.Text)
	}

	bad := strings.Replace(body, "{recipient}", "someone", 1)
	if w := santaPost(santaRouter(false), "/preview", bad); w.Code != 400 {
		t.Errorf("message without {recipient}: got %d", w.Code)
	}
}

type nullSender struct{}

func (nullSender) Send(string, santa.Letter) error       { return nil }
func (nullSender) SendNotice(string, santa.Notice) error { return nil }
func (nullSender) From() string                          { return "santa@example.com" }
func (nullSender) Check() error                          { return nil }

// wrongPassword can't log in, like a Gmail app password that was rotated but not updated on Fly
type wrongPassword struct{ nullSender }

func (wrongPassword) Check() error { return errors.New("535 Username and Password not accepted") }

// A mail login that fails stops everything before the year is even loaded: nothing drawn, locked or sent
func TestSantaSendNeedsMailLogin(t *testing.T) {
	r := gin.New()
	h := &SantaHandler{Mailer: wrongPassword{}}
	r.POST("/events/:id/send", h.Send)
	r.POST("/events/:id/test-send", h.TestSend)
	r.POST("/events/:id/participants/:participantId/resend", h.Resend)
	r.POST("/events/:id/check-addresses", h.CheckAddresses)
	for _, path := range []string{"/events/1/send", "/events/1/test-send", "/events/1/participants/1/resend", "/events/1/check-addresses"} {
		if w := santaPost(r, path, ""); w.Code != http.StatusBadGateway {
			t.Errorf("%s: got %d, want 502", path, w.Code)
		}
	}
}

// A test send can only go to an organizer; anyone else is refused before the year is even loaded
func TestSantaTestSendOnlyToOrganizers(t *testing.T) {
	t.Setenv("SANTA_ORGANIZERS", "evan@example.com,katya@example.com")
	r := gin.New()
	r.POST("/events/:id/test-send", (&SantaHandler{Mailer: nullSender{}}).TestSend)
	for _, body := range []string{`{"to":"julia@example.com"}`, `{"to":"evan@example.com.evil.com"}`, `{"to":`} {
		if w := santaPost(r, "/events/1/test-send", body); w.Code != http.StatusBadRequest {
			t.Errorf("%s: got %d, want 400", body, w.Code)
		}
	}
}

// A domain that takes no email is refused before anything is saved; each domain is looked up once,
// and a lookup that can't tell lets the address through
func TestSantaMailDomains(t *testing.T) {
	lookups := map[string]int{}
	h := &SantaHandler{MailDomain: func(_ context.Context, domain string) (bool, error) {
		lookups[domain]++
		if domain == "flaky.example" {
			return false, errors.New("i/o timeout")
		}
		return domain != "gmial.con", nil
	}}
	r := gin.New()
	r.POST("/events", h.CreateEvent)
	r.PUT("/events/:id", h.UpdateEvent)
	people := `[{"name":"Evan","email":"evan@example.com"},{"name":"Katya","email":"katya@example.com"},
		{"name":"Flaky","email":"f@flaky.example"},{"name":"Marisha","email":"marisha@gmial.con"}]`
	for _, method := range []string{"POST", "PUT"} {
		w := httptest.NewRecorder()
		req, _ := http.NewRequest(method, map[string]string{"POST": "/events", "PUT": "/events/1"}[method], strings.NewReader(santaBody(people, "")))
		req.Header.Set("Content-Type", "application/json")
		r.ServeHTTP(w, req)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "Marisha") || !strings.Contains(w.Body.String(), "gmial.con") {
			t.Errorf("%s: got %d %s, want 400 naming Marisha and gmial.con", method, w.Code, w.Body)
		}
	}
	if lookups["example.com"] != 2 || lookups["flaky.example"] != 2 {
		t.Errorf("lookups = %v, want each domain once per request", lookups)
	}
}

// Without email set up the inbox can't be read
func TestSantaScanNeedsInbox(t *testing.T) {
	r := gin.New()
	r.POST("/bounces/scan", (&SantaHandler{}).ScanBounces)
	if w := santaPost(r, "/bounces/scan", ""); w.Code != http.StatusServiceUnavailable {
		t.Errorf("got %d, want 503", w.Code)
	}
}

// A big provider's look-alike is refused even when it exists, with the likely meant domain
func TestSantaTypoDomain(t *testing.T) {
	r := gin.New()
	r.POST("/events", (&SantaHandler{}).CreateEvent)
	people := `[{"name":"Evan","email":"evan@example.com"},{"name":"Katya","email":"katya@example.com"},{"name":"Amr","email":"amr@gmial.com"}]`
	w := santaPost(r, "/events", santaBody(people, ""))
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "did you mean gmail.com?") {
		t.Errorf("got %d %s", w.Code, w.Body)
	}
}
