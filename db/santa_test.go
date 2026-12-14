package db

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gopherdebt/models"
	"gopherdebt/santa"
)

func santaPeople(gives_to ...string) []models.SantaParticipantRequest {
	names := []string{"Evan", "Marisha", "Katya", "Basant", "Julia", "Amr"}
	people := []models.SantaParticipantRequest{}
	for i, name := range names {
		p := models.SantaParticipantRequest{Name: name, Email: strings.ToLower(name) + "@example.com"}
		if len(gives_to) > 0 {
			p.GivesTo = strings.ToLower(gives_to[i]) + "@example.com"
		}
		people = append(people, p)
	}
	return people
}

// The 2026 draw is recorded; 2027 is a draft that must avoid it
func TestSantaRecordAndLastYear(t *testing.T) {
	d := testDB(t)
	organizer := testUser(t, d, 1)

	recorded, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{
		Year: 2026, Budget: 30, WishlistURL: "https://wishlist.com/x",
		Participants: santaPeople("Marisha", "Katya", "Basant", "Amr", "Evan", "Julia"),
	}, SantaRecorded)
	if err != nil {
		t.Fatal(err)
	}
	if recorded.Status != SantaRecorded || len(recorded.Participants) != 6 {
		t.Fatalf("recorded = %+v", recorded)
	}
	if recorded.Subject != santa.DefaultSubject || recorded.Message != santa.DefaultMessage ||
		recorded.Rules != santa.DefaultRules || recorded.MemeURL != santa.DefaultMemeURL {
		t.Errorf("texts left out didn't get the defaults: %+v", recorded.SantaEmailContent)
	}

	pairs, err := GetSantaLastYearPairs(d, 2027)
	if err != nil {
		t.Fatal(err)
	}
	got := []string{}
	for _, p := range pairs {
		got = append(got, p.Giver+"→"+p.Receiver)
	}
	sort.Strings(got)
	want := []string{
		"amr@example.com→julia@example.com", "basant@example.com→amr@example.com",
		"evan@example.com→marisha@example.com", "julia@example.com→evan@example.com",
		"katya@example.com→basant@example.com", "marisha@example.com→katya@example.com",
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("last year pairs = %v, want %v", got, want)
	}
	if pairs, _ := GetSantaLastYearPairs(d, 2026); len(pairs) != 0 {
		t.Errorf("2026 has no year before it, got %v", pairs)
	}

	// a draft year doesn't count as "last year"
	if _, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2027, Budget: 30, Participants: santaPeople()}, SantaDraft); err != nil {
		t.Fatal(err)
	}
	if pairs, _ := GetSantaLastYearPairs(d, 2028); len(pairs) != 6 {
		t.Errorf("2028 should still avoid 2026 (2027 is only a draft), got %d pairs", len(pairs))
	}

	if _, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2026, Budget: 30, Participants: santaPeople()}, SantaDraft); err != ErrDuplicate {
		t.Errorf("second 2026: got %v, want ErrDuplicate", err)
	}
	dup := santaPeople()
	dup[1].Email = "EVAN@example.com"
	if _, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2030, Budget: 30, Participants: dup}, SantaDraft); err != ErrDuplicate {
		t.Errorf("same email twice: got %v, want ErrDuplicate", err)
	}
}

func TestSantaDrawLocks(t *testing.T) {
	d := testDB(t)
	organizer := testUser(t, d, 1)
	event, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2027, Budget: 30, Participants: santaPeople()}, SantaDraft)
	if err != nil {
		t.Fatal(err)
	}

	subject, message, rules, meme := "Santa {year}", "Hi {name}\nyou give to {recipient}", "", ""
	edit := &models.SantaEventRequest{Year: 2027, Budget: 25, Participants: santaPeople()[:5],
		Subject: &subject, Message: &message, Rules: &rules, MemeURL: &meme}
	if event, err = UpdateSantaEvent(d, event.ID, edit); err != nil {
		t.Fatal(err)
	}
	if event.Budget != 25 || len(event.Participants) != 5 {
		t.Fatalf("after edit = %+v", event)
	}
	if want := (models.SantaEmailContent{Subject: subject, Message: message}); event.SantaEmailContent != want {
		t.Errorf("texts after edit = %+v, want %+v", event.SantaEmailContent, want)
	}

	ids := []int{}
	for _, p := range event.Participants {
		ids = append(ids, p.ID)
	}
	draw := map[int]int{}
	for i, id := range ids {
		draw[id] = ids[(i+1)%len(ids)]
	}
	if err := SaveSantaDraw(d, event.ID, map[int]int{ids[0]: ids[1]}); err != ErrSantaChanged {
		t.Errorf("partial draw: got %v, want ErrSantaChanged", err)
	}
	if err := SaveSantaDraw(d, event.ID, draw); err != nil {
		t.Fatal(err)
	}
	if err := SaveSantaDraw(d, event.ID, draw); err != ErrSantaLocked {
		t.Errorf("second draw: got %v, want ErrSantaLocked", err)
	}
	if _, err := UpdateSantaEvent(d, event.ID, edit); err != ErrSantaLocked {
		t.Errorf("edit after send: got %v, want ErrSantaLocked", err)
	}

	event, err = GetSantaEvent(d, event.ID)
	if err != nil {
		t.Fatal(err)
	}
	if event.Status != SantaSent || event.SentAt == nil {
		t.Errorf("status = %s, sent_at = %v", event.Status, event.SentAt)
	}
	if err := MarkSantaEmailed(d, ids[0]); err != nil {
		t.Fatal(err)
	}

	// the pairs are stored but never serialized
	events, err := GetSantaEvents(d)
	if err != nil {
		t.Fatal(err)
	}
	if events[0].Participants[0].ReceiverID == nil || events[0].Participants[0].EmailedAt == nil {
		t.Fatalf("draw or emailed_at not stored: %+v", events[0].Participants[0])
	}
	raw, err := json.Marshal(events)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "receiver") {
		t.Errorf("draw leaked into JSON: %s", raw)
	}

	if err := DeleteSantaEvent(d, event.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSantaEvent(d, event.ID); err != ErrNotFound {
		t.Errorf("after delete: got %v, want ErrNotFound", err)
	}
	if err := DeleteSantaEvent(d, event.ID); err != ErrNotFound {
		t.Errorf("second delete: got %v, want ErrNotFound", err)
	}
}
