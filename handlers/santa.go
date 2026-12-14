package handlers

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"gopherdebt/db"
	"gopherdebt/models"
	"gopherdebt/santa"
)

// SantaHandler serves Secret Santa: organizers (SANTA_ORGANIZERS) set up a year's participants, then
// one Send draws and emails everyone. The draw itself never leaves the server, because the
// organizers take part too: each only sees their own receiver.
type SantaHandler struct {
	DB     *sql.DB
	Mailer santa.Sender       // nil when SANTA_SMTP_USER / SANTA_SMTP_PASSWORD aren't set
	Inbox  santa.BounceReader // the same account's inbox, for bounces; nil like Mailer
	// MailDomain says whether a domain takes email (santa.CanReceiveMail); nil skips the check
	MailDomain func(ctx context.Context, domain string) (bool, error)
}

func NewSantaHandler(database *sql.DB) *SantaHandler {
	h := &SantaHandler{DB: database, MailDomain: santa.CanReceiveMail}
	if m := santa.MailerFromEnv(); m != nil {
		h.Mailer = m
	}
	if in := santa.InboxFromEnv(); in != nil {
		h.Inbox = in
	}
	return h
}

func santaFail(c *gin.Context, status int, msg string) {
	c.JSON(status, models.APIResponse{Success: false, Error: msg})
}

// OrganizerOnly lets only organizers through. Everyone else gets 404, as if the feature didn't exist.
func (h *SantaHandler) OrganizerOnly(c *gin.Context) {
	user_id := c.GetInt("userID")
	user, err := db.GetUserByID(h.DB, user_id)
	if err != nil && err != db.ErrNotFound {
		log.Printf("ERROR Santa OrganizerOnly: user %d: %v", user_id, err)
		santaFail(c, http.StatusInternalServerError, "Failed to load profile")
		c.Abort()
		return
	}
	if err == db.ErrNotFound || !santa.IsOrganizer(user.Email) {
		santaFail(c, http.StatusNotFound, "Not found")
		c.Abort()
		return
	}
	c.Set("santaEmail", user.Email)
	c.Next()
}

// cleanSantaEvent trims and checks a year's payload, writing a 400 on failure. A recorded past
// draw (record set) must also say who gave to whom: everyone gives once and receives once.
func cleanSantaEvent(c *gin.Context, req *models.SantaEventRequest, record bool) bool {
	req.WishlistURL = strings.TrimSpace(req.WishlistURL)
	if req.WishlistURL != "" && !santa.IsWebURL(req.WishlistURL) {
		santaFail(c, http.StatusBadRequest, "Wishlist link must start with https://")
		return false
	}
	content := models.SantaEmailContent{
		Subject: santa.DefaultSubject, Message: santa.DefaultMessage,
		Rules: santa.DefaultRules, MemeURL: santa.DefaultMemeURL,
	}
	for _, field := range []struct {
		given *string
		into  *string
	}{{req.Subject, &content.Subject}, {req.Message, &content.Message}, {req.Rules, &content.Rules}, {req.MemeURL, &content.MemeURL}} {
		if field.given != nil {
			*field.into = *field.given
		}
	}
	if !cleanSantaContent(c, &content) {
		return false
	}
	req.Subject, req.Message, req.Rules, req.MemeURL = &content.Subject, &content.Message, &content.Rules, &content.MemeURL
	if len(req.Participants) < santa.MinParticipants || len(req.Participants) > santa.MaxParticipants {
		santaFail(c, http.StatusBadRequest, "Secret Santa needs 3 to 30 participants")
		return false
	}
	emails := map[string]bool{}
	for i := range req.Participants {
		p := &req.Participants[i]
		p.Name = strings.TrimSpace(p.Name)
		p.Email = strings.TrimSpace(p.Email)
		p.GivesTo = strings.TrimSpace(p.GivesTo)
		if p.Name == "" {
			santaFail(c, http.StatusBadRequest, "Every participant needs a name")
			return false
		}
		key := db.SantaEmailKey(p.Email)
		if emails[key] {
			santaFail(c, http.StatusBadRequest, "Two participants have the email "+p.Email)
			return false
		}
		emails[key] = true
	}
	if !record {
		return true
	}
	received := map[string]bool{}
	for _, p := range req.Participants {
		to := db.SantaEmailKey(p.GivesTo)
		switch {
		case !emails[to]:
			santaFail(c, http.StatusBadRequest, p.Name+" gives to someone who isn't a participant")
			return false
		case to == db.SantaEmailKey(p.Email):
			santaFail(c, http.StatusBadRequest, p.Name+" can't give to themselves")
			return false
		case received[to]:
			santaFail(c, http.StatusBadRequest, "Someone receives two gifts: everyone must receive exactly one")
			return false
		}
		received[to] = true
	}
	return true
}

// cleanSantaContent trims the email texts (line breaks inside stay) and checks them, writing a 400
func cleanSantaContent(c *gin.Context, content *models.SantaEmailContent) bool {
	unix := func(s string) string { return strings.ReplaceAll(strings.ReplaceAll(s, "\r\n", "\n"), "\r", "\n") }
	content.Subject = strings.TrimSpace(content.Subject)
	content.Message = strings.TrimSpace(unix(content.Message))
	content.Rules = strings.TrimSpace(unix(content.Rules))
	content.MemeURL = strings.TrimSpace(content.MemeURL)
	if err := santa.CheckContent(content.Subject, content.Message, content.Rules, content.MemeURL); err != nil {
		santaFail(c, http.StatusBadRequest, err.Error())
		return false
	}
	return true
}

func bindSantaEvent(c *gin.Context, record bool) (*models.SantaEventRequest, bool) {
	var req models.SantaEventRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		santaFail(c, http.StatusBadRequest, "Invalid request: "+err.Error())
		return nil, false
	}
	return &req, cleanSantaEvent(c, &req, record)
}

const domain_timeout = 5 * time.Second

// checkDomains refuses an address whose domain looks like a typo of a big provider's (gmial.com) or
// surely takes no email (gmail.con), writing a 400. A lookup that can't tell (e.g. a DNS timeout)
// lets the address through.
func (h *SantaHandler) checkDomains(c *gin.Context, participants []models.SantaParticipantRequest) bool {
	for _, p := range participants {
		domain := santa.EmailDomain(p.Email)
		if known := santa.LikelyTypo(domain); known != "" {
			santaFail(c, http.StatusBadRequest, fmt.Sprintf("%s's email ends in %s: did you mean %s?", p.Name, domain, known))
			return false
		}
	}
	if h.MailDomain == nil {
		return true
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), domain_timeout)
	defer cancel()
	takes_mail := map[string]bool{}
	for _, p := range participants {
		domain := santa.EmailDomain(p.Email)
		ok, seen := takes_mail[domain]
		if !seen {
			can, err := h.MailDomain(ctx, domain)
			if err != nil {
				log.Printf("WARN Santa domain check %s: %v", domain, err)
				can = true
			}
			takes_mail[domain], ok = can, can
		}
		if !ok {
			santaFail(c, http.StatusBadRequest, fmt.Sprintf("%s's email can't receive mail: %s doesn't exist or takes no email. Check for a typo", p.Name, domain))
			return false
		}
	}
	return true
}

// withMyRecipient fills in the caller's own receiver, the only pair anyone sees
func withMyRecipient(e *models.SantaEvent, email string) *models.SantaEvent {
	names := map[int]string{}
	for _, p := range e.Participants {
		names[p.ID] = p.Name
	}
	for _, p := range e.Participants {
		if db.SantaEmailKey(p.Email) == db.SantaEmailKey(email) && p.ReceiverID != nil {
			e.MyRecipient = names[*p.ReceiverID]
		}
	}
	return e
}

// santaDBFail maps the db layer's errors to responses
func santaDBFail(c *gin.Context, op string, event_id int, err error) {
	switch {
	case err == db.ErrNotFound:
		santaFail(c, http.StatusNotFound, "Secret Santa year not found")
	case err == db.ErrDuplicate:
		santaFail(c, http.StatusConflict, "That year already exists, or two participants share an email")
	case err == db.ErrSantaLocked:
		santaFail(c, http.StatusConflict, "This year is already drawn and can't change")
	case err == db.ErrSantaChanged:
		santaFail(c, http.StatusConflict, "The participants just changed. Reload and try again")
	default:
		log.Printf("ERROR Santa %s: event %d: %v", op, event_id, err)
		santaFail(c, http.StatusInternalServerError, "Secret Santa failed, please try again")
	}
}

// loadEvent parses :id and loads the year, writing the error response on failure
func (h *SantaHandler) loadEvent(c *gin.Context) (*models.SantaEvent, bool) {
	event_id, ok := paramID(c, "id", "Secret Santa")
	if !ok {
		return nil, false
	}
	event, err := db.GetSantaEvent(h.DB, event_id)
	if err != nil {
		santaDBFail(c, "GetSantaEvent", event_id, err)
		return nil, false
	}
	return event, true
}

func (h *SantaHandler) respondEvent(c *gin.Context, status, event_id int) {
	event, err := db.GetSantaEvent(h.DB, event_id)
	if err != nil {
		santaDBFail(c, "GetSantaEvent", event_id, err)
		return
	}
	c.JSON(status, models.APIResponse{Success: true, Data: withMyRecipient(event, c.GetString("santaEmail"))})
}

// GetEvents returns every year, newest first
func (h *SantaHandler) GetEvents(c *gin.Context) {
	events, err := db.GetSantaEvents(h.DB)
	if err != nil {
		santaDBFail(c, "GetSantaEvents", 0, err)
		return
	}
	for i := range events {
		withMyRecipient(&events[i], c.GetString("santaEmail"))
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: events})
}

// CreateEvent starts a draft year
func (h *SantaHandler) CreateEvent(c *gin.Context) {
	req, ok := bindSantaEvent(c, false)
	if !ok || !h.checkDomains(c, req.Participants) {
		return
	}
	event, err := db.CreateSantaEvent(h.DB, c.GetInt("userID"), req, db.SantaDraft)
	if err != nil {
		santaDBFail(c, "CreateSantaEvent", 0, err)
		return
	}
	h.respondEvent(c, http.StatusCreated, event.ID)
}

// RecordEvent types in a past year's draw (sent outside the app), so the next draw avoids its pairs
func (h *SantaHandler) RecordEvent(c *gin.Context) {
	req, ok := bindSantaEvent(c, true)
	if !ok {
		return
	}
	event, err := db.CreateSantaEvent(h.DB, c.GetInt("userID"), req, db.SantaRecorded)
	if err != nil {
		santaDBFail(c, "RecordSantaEvent", 0, err)
		return
	}
	h.respondEvent(c, http.StatusCreated, event.ID)
}

// UpdateEvent edits a draft year
func (h *SantaHandler) UpdateEvent(c *gin.Context) {
	event_id, ok := paramID(c, "id", "Secret Santa")
	if !ok {
		return
	}
	req, ok := bindSantaEvent(c, false)
	if !ok || !h.checkDomains(c, req.Participants) {
		return
	}
	if _, err := db.UpdateSantaEvent(h.DB, event_id, req); err != nil {
		santaDBFail(c, "UpdateSantaEvent", event_id, err)
		return
	}
	h.respondEvent(c, http.StatusOK, event_id)
}

// DeleteEvent removes a year (a sent one too, e.g. a mistake)
func (h *SantaHandler) DeleteEvent(c *gin.Context) {
	event_id, ok := paramID(c, "id", "Secret Santa")
	if !ok {
		return
	}
	if err := db.DeleteSantaEvent(h.DB, event_id); err != nil {
		santaDBFail(c, "DeleteSantaEvent", event_id, err)
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Message: "Secret Santa year deleted"})
}

// draw makes a draw for the year: giver participant ID → receiver ID. With avoid_last_year set (the
// real draw) it avoids last year's pairs. A test draw mustn't: which names never come up in many
// test draws would give last year's real draw away.
func (h *SantaHandler) draw(c *gin.Context, event *models.SantaEvent, avoid_last_year bool) (map[int]int, bool) {
	last_year := []db.SantaEmailPair{}
	if avoid_last_year {
		var err error
		if last_year, err = db.GetSantaLastYearPairs(h.DB, event.Year); err != nil {
			santaDBFail(c, "GetSantaLastYearPairs", event.ID, err)
			return nil, false
		}
	}
	index := map[string]int{}
	for i, p := range event.Participants {
		index[db.SantaEmailKey(p.Email)] = i
	}
	banned := map[santa.Pair]bool{}
	for _, pair := range last_year {
		giver, ok_giver := index[pair.Giver]
		receiver, ok_receiver := index[pair.Receiver]
		if ok_giver && ok_receiver {
			banned[santa.Pair{Giver: giver, Receiver: receiver}] = true
		}
	}
	receivers, err := santa.Draw(len(event.Participants), banned, santa.NewRand())
	if errors.Is(err, santa.ErrNoValidDraw) {
		santaFail(c, http.StatusConflict, "No draw gives everyone someone new compared to last year. Add more participants")
		return nil, false
	}
	if err != nil {
		santaFail(c, http.StatusBadRequest, "Secret Santa needs 3 to 30 participants")
		return nil, false
	}
	draw := map[int]int{}
	for giver, receiver := range receivers {
		draw[event.Participants[giver].ID] = event.Participants[receiver].ID
	}
	return draw, true
}

func letterFor(event *models.SantaEvent, giver models.SantaParticipant, receiver_name string) santa.Letter {
	return santa.Letter{
		Year:         event.Year,
		GiverName:    giver.Name,
		GiverEmail:   giver.Email,
		ReceiverName: receiver_name,
		Budget:       event.Budget,
		WishlistURL:  event.WishlistURL,
		Subject:      event.Subject,
		Message:      event.Message,
		Rules:        event.Rules,
		MemeURL:      event.MemeURL,
	}
}

// GetDefaults returns the email texts a first year starts with
func (h *SantaHandler) GetDefaults(c *gin.Context) {
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: models.SantaEmailContent{
		Subject: santa.DefaultSubject, Message: santa.DefaultMessage,
		Rules: santa.DefaultRules, MemeURL: santa.DefaultMemeURL,
	}})
}

// Preview renders one letter exactly as it would be sent (same code as Send), from unsaved texts.
// Nothing is drawn, saved or sent; the recipient is whoever the caller passes.
func (h *SantaHandler) Preview(c *gin.Context) {
	var req models.SantaPreviewRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		santaFail(c, http.StatusBadRequest, "Invalid request: "+err.Error())
		return
	}
	req.WishlistURL = strings.TrimSpace(req.WishlistURL)
	if req.WishlistURL != "" && !santa.IsWebURL(req.WishlistURL) {
		santaFail(c, http.StatusBadRequest, "Wishlist link must start with https://")
		return
	}
	if !cleanSantaContent(c, &req.SantaEmailContent) {
		return
	}
	letter := santa.Letter{
		Year:         req.Year,
		GiverName:    strings.TrimSpace(req.GiverName),
		GiverEmail:   strings.TrimSpace(req.GiverEmail),
		ReceiverName: strings.TrimSpace(req.RecipientName),
		Budget:       req.Budget,
		WishlistURL:  req.WishlistURL,
		Subject:      req.Subject,
		Message:      req.Message,
		Rules:        req.Rules,
		MemeURL:      req.MemeURL,
	}
	text, html, err := letter.Render()
	if err != nil {
		log.Printf("ERROR Santa Preview: %v", err)
		santaFail(c, http.StatusInternalServerError, "Failed to render the email")
		return
	}
	from := "(email isn't set up on the server)"
	if h.Mailer != nil {
		from = santa.FromHeader(h.Mailer.From())
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: models.SantaPreview{
		From: from, To: letter.GiverEmail, Subject: letter.FullSubject(), HTML: html, Text: text,
	}})
}

// mailerReady makes sure email can go out, logging in first: a year is only drawn and locked once
// the password is known to work
func (h *SantaHandler) mailerReady(c *gin.Context) bool {
	if h.Mailer == nil {
		santaFail(c, http.StatusServiceUnavailable, "Email isn't set up on the server (SANTA_SMTP_USER / SANTA_SMTP_PASSWORD)")
		return false
	}
	if err := h.Mailer.Check(); err != nil {
		log.Printf("ERROR Santa mail login: %v", err)
		santaFail(c, http.StatusBadGateway, "Couldn't log in to the email account, so nothing was drawn or sent. Check SANTA_SMTP_PASSWORD")
		return false
	}
	return true
}

// GetOrganizers lists who a test send can go to: every organizer, with their account's name
func (h *SantaHandler) GetOrganizers(c *gin.Context) {
	organizers := []models.SantaOrganizer{}
	for _, email := range santa.Organizers() {
		o := models.SantaOrganizer{Email: email, Name: email}
		user, err := db.GetUserByEmail(h.DB, email)
		if err != nil && err != db.ErrNotFound {
			santaDBFail(c, "GetUserByEmail", 0, err)
			return
		}
		if err == nil {
			o.Name = user.Name
		}
		organizers = append(organizers, o)
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: organizers})
}

// TestSend makes a throwaway draw (last year's pairs allowed) and emails every letter to one
// organizer (the caller unless "to" names another), marked as a test. Nothing is saved, so the real draw stays secret. Only organizers
// can receive test letters, so a made-up pair never reaches another participant.
func (h *SantaHandler) TestSend(c *gin.Context) {
	if !h.mailerReady(c) {
		return
	}
	var req models.SantaTestSendRequest
	if c.Request.ContentLength != 0 {
		if err := c.ShouldBindJSON(&req); err != nil {
			santaFail(c, http.StatusBadRequest, "Invalid request: "+err.Error())
			return
		}
	}
	to := c.GetString("santaEmail")
	if req.To = strings.TrimSpace(req.To); req.To != "" {
		if !santa.IsOrganizer(req.To) {
			santaFail(c, http.StatusBadRequest, "Test emails can only go to an organizer")
			return
		}
		to = req.To
	}
	event, ok := h.loadEvent(c)
	if !ok {
		return
	}
	if event.Status != db.SantaDraft {
		santaFail(c, http.StatusConflict, "This year is already drawn")
		return
	}
	draw, ok := h.draw(c, event, false)
	if !ok {
		return
	}
	names := map[int]string{}
	for _, p := range event.Participants {
		names[p.ID] = p.Name
	}
	failed := []string{}
	for _, p := range event.Participants {
		letter := letterFor(event, p, names[draw[p.ID]])
		letter.Test = true
		if err := h.Mailer.Send(to, letter); err != nil {
			log.Printf("ERROR Santa TestSend: event %d, letter for participant %d: %v", event.ID, p.ID, err)
			failed = append(failed, p.Name)
		}
	}
	c.JSON(http.StatusOK, models.APIResponse{
		Success: true,
		Data:    gin.H{"sent_to": to, "sent": len(event.Participants) - len(failed), "failed": failed},
	})
}

// Send draws the year, locks it and emails every participant their receiver
func (h *SantaHandler) Send(c *gin.Context) {
	if !h.mailerReady(c) {
		return
	}
	event, ok := h.loadEvent(c)
	if !ok {
		return
	}
	if event.Status != db.SantaDraft {
		santaFail(c, http.StatusConflict, "This year is already drawn")
		return
	}
	bounced := []string{}
	for _, p := range event.Participants {
		if p.AddressStatus == db.SantaAddressBounced {
			bounced = append(bounced, p.Name+" ("+p.Email+")")
		}
	}
	if len(bounced) > 0 {
		santaFail(c, http.StatusConflict, "These addresses bounced, so their emails wouldn't arrive: "+strings.Join(bounced, ", ")+". Fix them (Edit), then Check addresses again")
		return
	}
	draw, ok := h.draw(c, event, true)
	if !ok {
		return
	}
	if err := db.SaveSantaDraw(h.DB, event.ID, draw); err != nil {
		santaDBFail(c, "SaveSantaDraw", event.ID, err)
		return
	}

	failed := []string{}
	if event, ok = h.loadEvent(c); !ok {
		return
	}
	names := map[int]string{}
	for _, p := range event.Participants {
		names[p.ID] = p.Name
	}
	for _, p := range event.Participants {
		if !h.sendLetter(event, p, names) {
			failed = append(failed, p.Name)
		}
	}
	if event, ok = h.loadEvent(c); !ok {
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{
		Success: true,
		Data:    models.SantaSendResult{Event: withMyRecipient(event, c.GetString("santaEmail")), Failed: failed},
	})
}

// sendLetter emails one participant of a drawn year and records it; false when it didn't go out
func (h *SantaHandler) sendLetter(event *models.SantaEvent, p models.SantaParticipant, names map[int]string) bool {
	if p.ReceiverID == nil {
		return false
	}
	if err := h.Mailer.Send(p.Email, letterFor(event, p, names[*p.ReceiverID])); err != nil {
		log.Printf("ERROR Santa Send: event %d, participant %d: %v", event.ID, p.ID, err)
		return false
	}
	if err := db.MarkSantaEmailed(h.DB, p.ID); err != nil {
		log.Printf("ERROR Santa MarkSantaEmailed: participant %d: %v", p.ID, err)
	}
	return true
}

// Resend emails one participant of a sent year again, with the same receiver
func (h *SantaHandler) Resend(c *gin.Context) {
	if !h.mailerReady(c) {
		return
	}
	participant_id, ok := paramID(c, "participantId", "participant")
	if !ok {
		return
	}
	event, ok := h.loadEvent(c)
	if !ok {
		return
	}
	if event.Status != db.SantaSent {
		santaFail(c, http.StatusConflict, "Only a sent year's emails can be resent")
		return
	}
	names := map[int]string{}
	var target *models.SantaParticipant
	for i, p := range event.Participants {
		names[p.ID] = p.Name
		if p.ID == participant_id {
			target = &event.Participants[i]
		}
	}
	if target == nil {
		santaFail(c, http.StatusNotFound, "Participant not found")
		return
	}
	if !h.sendLetter(event, *target, names) {
		santaFail(c, http.StatusBadGateway, "The email to "+target.Name+" didn't go out, please try again")
		return
	}
	h.respondEvent(c, http.StatusOK, event.ID)
}

// CheckAddresses emails the check notice (no names, so it gives nothing away) to each participant of
// a draft year whose address isn't checked yet, or bounced before. An address that doesn't exist
// bounces it back to the sending account's inbox, which ScanBounces reads.
func (h *SantaHandler) CheckAddresses(c *gin.Context) {
	if !h.mailerReady(c) {
		return
	}
	event, ok := h.loadEvent(c)
	if !ok {
		return
	}
	if event.Status != db.SantaDraft {
		santaFail(c, http.StatusConflict, "This year is already drawn")
		return
	}
	sent, failed := 0, []string{}
	for _, p := range event.Participants {
		if p.AddressStatus == db.SantaAddressOK || p.AddressStatus == db.SantaAddressPending {
			continue
		}
		at := time.Now()
		if err := h.Mailer.SendNotice(p.Email, santa.Notice{Year: event.Year, Name: p.Name}); err != nil {
			log.Printf("ERROR Santa CheckAddresses: event %d, participant %d: %v", event.ID, p.ID, err)
			failed = append(failed, p.Name)
			continue
		}
		if err := db.MarkSantaAddressChecked(h.DB, p.Email, at); err != nil {
			log.Printf("ERROR Santa MarkSantaAddressChecked: participant %d: %v", p.ID, err)
			failed = append(failed, p.Name)
			continue
		}
		sent++
	}
	if event, ok = h.loadEvent(c); !ok {
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{
		Success: true,
		Data:    models.SantaCheckResult{Event: withMyRecipient(event, c.GetString("santaEmail")), Sent: sent, Failed: failed},
	})
}

// ScanBounces reads the sending account's inbox for bounces to the address checks still waiting and
// records them. When no check is waiting, nothing is read.
func (h *SantaHandler) ScanBounces(c *gin.Context) {
	if h.Inbox == nil {
		santaFail(c, http.StatusServiceUnavailable, "Email isn't set up on the server (SANTA_SMTP_USER / SANTA_SMTP_PASSWORD)")
		return
	}
	now := time.Now()
	since, waiting, err := db.SantaBounceWindow(h.DB, now)
	if err != nil {
		santaDBFail(c, "SantaBounceWindow", 0, err)
		return
	}
	if !waiting {
		c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{"read": false, "bounced": 0}})
		return
	}
	bounces, err := h.Inbox.Bounces(since)
	if err != nil {
		log.Printf("ERROR Santa ScanBounces: %v", err)
		santaFail(c, http.StatusBadGateway, "Couldn't read the email account's inbox for bounces, please try again")
		return
	}
	bounced, err := db.ApplySantaBounces(h.DB, bounces, now)
	if err != nil {
		santaDBFail(c, "ApplySantaBounces", 0, err)
		return
	}
	c.JSON(http.StatusOK, models.APIResponse{Success: true, Data: gin.H{"read": true, "bounced": bounced}})
}
