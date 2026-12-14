package santa

import (
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"net/mail"
	"strings"
	"testing"
)

func testRand(seed uint64) *rand.Rand {
	return rand.New(rand.NewPCG(seed, seed))
}

// checkCircle fails unless receivers is one circle through all n people with no banned pair
func checkCircle(t *testing.T, receivers []int, n int, banned map[Pair]bool) {
	t.Helper()
	if len(receivers) != n {
		t.Fatalf("got %d receivers, want %d", len(receivers), n)
	}
	seen := map[int]bool{}
	for giver, receiver := range receivers {
		if giver == receiver {
			t.Fatalf("%d draws themselves", giver)
		}
		if seen[receiver] {
			t.Fatalf("%d receives twice", receiver)
		}
		seen[receiver] = true
		if banned[Pair{giver, receiver}] {
			t.Fatalf("banned pair %d → %d drawn", giver, receiver)
		}
	}
	// walking from 0 must visit everyone before coming back
	at, steps := 0, 0
	for {
		at = receivers[at]
		steps++
		if at == 0 {
			break
		}
	}
	if steps != n {
		t.Fatalf("circle of %d, want one circle of %d", steps, n)
	}
}

func TestDrawIsOneCircle(t *testing.T) {
	for n := MinParticipants; n <= 10; n++ {
		for seed := uint64(0); seed < 200; seed++ {
			receivers, err := Draw(n, nil, testRand(seed))
			if err != nil {
				t.Fatal(err)
			}
			checkCircle(t, receivers, n, nil)
		}
	}
}

// 2026: Evan→Marisha, Katya→Basant, Julia→Evan, Amr→Julia, Marisha→Katya, Basant→Amr.
// The next draw must give everyone someone new.
func TestDrawAvoidsLastYear(t *testing.T) {
	const evan, marisha, katya, basant, julia, amr = 0, 1, 2, 3, 4, 5
	banned := map[Pair]bool{
		{evan, marisha}: true, {katya, basant}: true, {julia, evan}: true,
		{amr, julia}: true, {marisha, katya}: true, {basant, amr}: true,
	}
	for seed := uint64(0); seed < 1000; seed++ {
		receivers, err := Draw(6, banned, testRand(seed))
		if err != nil {
			t.Fatal(err)
		}
		checkCircle(t, receivers, 6, banned)
	}
}

// Every other person is about equally likely, so nobody keeps drawing the same name
func TestDrawIsFair(t *testing.T) {
	const n, runs = 6, 60_000
	counts := make([]int, n)
	rng := testRand(42)
	for i := 0; i < runs; i++ {
		receivers, err := Draw(n, nil, rng)
		if err != nil {
			t.Fatal(err)
		}
		counts[receivers[0]]++
	}
	if counts[0] != 0 {
		t.Fatalf("drew themselves %d times", counts[0])
	}
	want := runs / (n - 1)
	for r := 1; r < n; r++ {
		if diff := counts[r] - want; diff > want/20 || diff < -want/20 {
			t.Errorf("receiver %d drawn %d times, want about %d", r, counts[r], want)
		}
	}
}

func TestDrawLimits(t *testing.T) {
	if _, err := Draw(2, nil, testRand(1)); err != ErrTooFew {
		t.Errorf("2 people: got %v, want ErrTooFew", err)
	}
	if _, err := Draw(MaxParticipants+1, nil, testRand(1)); err != ErrTooMany {
		t.Errorf("too many: got %v, want ErrTooMany", err)
	}
	// 3 people have only two circles; banning one link of each leaves none
	banned := map[Pair]bool{{0, 1}: true, {0, 2}: true}
	if _, err := Draw(3, banned, testRand(1)); err != ErrNoValidDraw {
		t.Errorf("impossible draw: got %v, want ErrNoValidDraw", err)
	}
}

func TestIsOrganizer(t *testing.T) {
	t.Setenv("SANTA_ORGANIZERS", " Evan@Example.com , katya@example.org")
	for email, want := range map[string]bool{
		"evan@example.com":    true,
		" KATYA@example.org ": true,
		"someone@example.com": false,
		"":                    false,
	} {
		if got := IsOrganizer(email); got != want {
			t.Errorf("IsOrganizer(%q) = %v, want %v", email, got, want)
		}
	}
	t.Setenv("SANTA_ORGANIZERS", "")
	if IsOrganizer("evan@example.com") {
		t.Error("unset SANTA_ORGANIZERS must let nobody in")
	}
}

// Names are escaped in the HTML, and the plain text has no tags
func TestRender(t *testing.T) {
	l := Letter{Year: 2027, GiverName: "<b>Evan</b>", ReceiverName: "Marisha", Budget: 30, WishlistURL: "https://wishlist.com/x"}
	text, html, err := l.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "<b>Evan</b>") || !strings.Contains(html, "&lt;b&gt;Evan&lt;/b&gt;") {
		t.Error("giver name not escaped in HTML")
	}
	if !strings.Contains(html, `href="https://wishlist.com/x"`) || !strings.Contains(text, "https://wishlist.com/x") {
		t.Error("wishlist link missing")
	}
	if strings.Contains(text, "<i>") || !strings.Contains(text, "this year is... Marisha!") {
		t.Errorf("unexpected text body:\n%s", text)
	}
	if strings.Contains(html, "TEST EMAIL") {
		t.Error("real letter carries the test banner")
	}
	if !strings.Contains(html, `<img src="`+MemeURL+`" width="300" height="158"`) {
		t.Error("the meme is missing")
	}

	l.Test, l.GiverEmail, l.WishlistURL = true, "evan@example.com", ""
	text, html, err = l.Render()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(html, "TEST EMAIL") || !strings.Contains(text, "TEST EMAIL") || !strings.HasPrefix(l.Subject(), "[TEST]") {
		t.Error("test letter lacks its banner or subject prefix")
	}
	if strings.Contains(html, "Wishlist") {
		t.Error("wishlist line shown without a link")
	}
}

// A javascript: link can't get into the email
func TestRenderUnsafeLink(t *testing.T) {
	_, html, err := Letter{Year: 2027, WishlistURL: "javascript:alert(1)"}.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "javascript:") {
		t.Error("unsafe URL rendered")
	}
}

func TestBuildMessage(t *testing.T) {
	raw, err := buildMessage("santa@example.com", "Marisha <marisha@example.com>", Letter{Year: 2027, GiverName: "Marisha", ReceiverName: "Katya", Budget: 30})
	if err != nil {
		t.Fatal(err)
	}
	msg, err := mail.ReadMessage(strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if got := msg.Header.Get("To"); got != "<marisha@example.com>" {
		t.Errorf("To = %q", got)
	}
	subject, err := new(mime.WordDecoder).DecodeHeader(msg.Header.Get("Subject"))
	if err != nil || subject != "Secret Santa 🎅🏻✨" {
		t.Errorf("Subject = %q (%v)", subject, err)
	}
	media, params, err := mime.ParseMediaType(msg.Header.Get("Content-Type"))
	if err != nil || media != "multipart/alternative" {
		t.Fatalf("Content-Type = %q (%v)", media, err)
	}
	parts := multipart.NewReader(msg.Body, params["boundary"])
	types := []string{}
	for {
		p, err := parts.NextPart()
		if err != nil {
			break
		}
		types = append(types, strings.SplitN(p.Header.Get("Content-Type"), ";", 2)[0])
	}
	if strings.Join(types, ",") != "text/plain,text/html" {
		t.Errorf("parts = %v, want text/plain then text/html", types)
	}

	if _, err := buildMessage("santa@example.com", "not an email", Letter{}); err == nil {
		t.Error("bad recipient accepted")
	}
	if _, err := buildMessage("santa@example.com\r\nBcc: x@example.com", "a@example.com", Letter{}); err == nil {
		t.Error("header injection in sender accepted")
	}
}
