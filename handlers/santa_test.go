package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"gopherdebt/models"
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
