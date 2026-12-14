package db

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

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

// Address checks: unchecked → pending → ok, or bounced (only by a bounce that came after the notice);
// they follow the email across years, and an old check counts as none
func TestSantaAddressChecks(t *testing.T) {
	d := testDB(t)
	organizer := testUser(t, d, 1)
	event, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2027, Budget: 30, Participants: santaPeople()}, SantaDraft)
	if err != nil {
		t.Fatal(err)
	}
	status := func() map[string]string {
		t.Helper()
		e, err := GetSantaEvent(d, event.ID)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, p := range e.Participants {
			out[p.Name] = p.AddressStatus
			if p.AddressStatus == SantaAddressBounced && p.AddressBounce == "" {
				t.Errorf("%s bounced without a reason", p.Name)
			}
		}
		return out
	}
	if s := status(); s["Evan"] != SantaAddressUnchecked {
		t.Fatalf("before any check: %v", s)
	}
	if _, waiting, err := SantaBounceWindow(d, time.Now()); err != nil || waiting {
		t.Fatalf("window with no checks: %v %v", waiting, err)
	}

	checked := time.Now().Add(-5 * time.Minute)
	for _, email := range []string{"EVAN@example.com", "katya@example.com", "marisha@example.com"} {
		if err := MarkSantaAddressChecked(d, email, checked); err != nil {
			t.Fatal(err)
		}
	}
	// Julia was checked long ago: that counts as never
	if err := MarkSantaAddressChecked(d, "julia@example.com", time.Now().Add(-santa.CheckValidFor-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if s := status(); s["Evan"] != SantaAddressPending || s["Julia"] != SantaAddressUnchecked || s["Basant"] != SantaAddressUnchecked {
		t.Fatalf("after the notices: %v", s)
	}
	since, waiting, err := SantaBounceWindow(d, time.Now())
	if err != nil || !waiting || since.Sub(checked).Abs() > time.Second {
		t.Fatalf("window = %v %v %v, want %v", since, waiting, err, checked)
	}

	// Read too early: nothing bounced yet, but CheckWait hasn't passed, so still pending
	if _, err := ApplySantaBounces(d, nil, checked.Add(santa.CheckWait/2)); err != nil {
		t.Fatal(err)
	}
	if s := status(); s["Evan"] != SantaAddressPending {
		t.Fatalf("read before CheckWait: %v", s)
	}

	bounced, err := ApplySantaBounces(d, []santa.Bounce{
		{Email: "katya@example.com", At: checked.Add(10 * time.Second), Reason: "550 5.1.1 no such user"},
		{Email: "marisha@example.com", At: checked.Add(-time.Hour), Reason: "an old bounce, from before the check"},
		{Email: "stranger@example.com", At: checked.Add(time.Second), Reason: "not a participant"},
	}, time.Now())
	if err != nil || bounced != 1 {
		t.Fatalf("bounced = %d (%v), want 1", bounced, err)
	}
	if s := status(); s["Evan"] != SantaAddressOK || s["Katya"] != SantaAddressBounced || s["Marisha"] != SantaAddressOK {
		t.Fatalf("after the read: %v", s)
	}
	if _, waiting, _ := SantaBounceWindow(d, time.Now()); waiting {
		t.Error("window still open after everything was read")
	}

	// Checking a bounced address again starts over
	if err := MarkSantaAddressChecked(d, "katya@example.com", time.Now()); err != nil {
		t.Fatal(err)
	}
	if s := status(); s["Katya"] != SantaAddressPending {
		t.Errorf("re-checked: %v", s)
	}

	// The check follows the email into another year
	next, err := CreateSantaEvent(d, organizer, &models.SantaEventRequest{Year: 2028, Budget: 30, Participants: santaPeople()}, SantaDraft)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range next.Participants {
		if p.Name == "Evan" && p.AddressStatus != SantaAddressOK {
			t.Errorf("Evan in 2028: %s, want ok", p.AddressStatus)
		}
	}
}
