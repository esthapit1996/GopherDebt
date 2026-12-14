package santa

import (
	"math/rand/v2"
	"mime"
	"mime/multipart"
	"net/mail"
	"os"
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
	if got := strings.Join(Organizers(), ","); got != "evan@example.com,katya@example.org" {
		t.Errorf("Organizers() = %q", got)
	}
	t.Setenv("SANTA_ORGANIZERS", "")
	if len(Organizers()) != 0 {
		t.Error("unset SANTA_ORGANIZERS must list nobody")
	}
	if IsOrganizer("evan@example.com") {
		t.Error("unset SANTA_ORGANIZERS must let nobody in")
	}
}

func defaultLetter(l Letter) Letter {
	l.Subject, l.Message, l.Rules, l.MemeURL = DefaultSubject, DefaultMessage, DefaultRules, DefaultMemeURL
	return l
}

// dropBlankLines removes blank lines, which don't show in an HTML email
func dropBlankLines(s string) string {
	lines := []string{}
	for _, line := range strings.Split(s, "\n") {
		if strings.TrimSpace(line) != "" {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// With the default texts, the email is what the app sent before the texts became editable
// (testdata was rendered by that code), apart from blank lines in the HTML source
func TestRenderDefaultsUnchanged(t *testing.T) {
	for _, l := range []Letter{
		{Year: 2027, GiverName: "Evan", ReceiverName: "Marisha", Budget: 30, WishlistURL: "https://wishlist.com/gift-exchange/join/example"},
		{Year: 2027, GiverName: "Katya", ReceiverName: "Basant", Budget: 25},
	} {
		_, html, err := defaultLetter(l).Render()
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile("testdata/letter_" + l.GiverName + ".html")
		if err != nil {
			t.Fatal(err)
		}
		if dropBlankLines(html) != dropBlankLines(string(want)) {
			t.Errorf("%s's letter changed:\n--- got\n%s\n--- want\n%s", l.GiverName, html, want)
		}
	}
	if got := defaultLetter(Letter{}).FullSubject(); got != "Secret Santa 🎅🏻✨" {
		t.Errorf("subject = %q", got)
	}
}

// Typed text is escaped, names stay bold italic, placeholders are filled in
func TestRenderEditedTexts(t *testing.T) {
	l := Letter{
		Year: 2028, GiverName: "<b>Evan</b>", ReceiverName: "Marisha", Budget: 40, WishlistURL: "https://wishlist.com/x",
		Subject: "Santa {year} for {name}",
		Message: "Hi {name} & co,\n<script>x</script> you give to {recipient}",
		Rules:   "Max {budget}€\n\n  Wishes: {wishlist}  \n",
		MemeURL: "https://example.com/meme.gif",
	}
	text, html, err := l.Render()
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"Hi <b><i>&lt;b&gt;Evan&lt;/b&gt;</i></b> &amp; co,<br>\n&lt;script&gt;x&lt;/script&gt; you give to <b><i>Marisha</i></b>",
		"- Max 40€<br>\n- Wishes: <a href=\"https://wishlist.com/x\">Link to Wishlist</a><br>",
		`<img src="https://example.com/meme.gif" width="300" height="158"`,
	} {
		if !strings.Contains(html, want) {
			t.Errorf("HTML lacks %q:\n%s", want, html)
		}
	}
	if strings.Contains(html, "<script>") || strings.Count(html, "- ") != 2 {
		t.Errorf("unexpected HTML:\n%s", html)
	}
	for _, want := range []string{"Hi <b>Evan</b> & co,\n<script>x</script> you give to Marisha", "- Max 40€\n- Wishes: https://wishlist.com/x\n"} {
		if !strings.Contains(text, want) {
			t.Errorf("text lacks %q:\n%s", want, text)
		}
	}
	if got := l.FullSubject(); got != "Santa 2028 for <b>Evan</b>" {
		t.Errorf("subject = %q", got)
	}

	l.Test, l.GiverEmail = true, "evan@example.com"
	text, html, _ = l.Render()
	if !strings.Contains(html, "TEST EMAIL") || !strings.Contains(text, "TEST EMAIL") || !strings.HasPrefix(l.FullSubject(), "[TEST] ") {
		t.Error("test letter lacks its banner or subject prefix")
	}
}

// No wishlist link drops the lines that need one; no rules drops the heading; no meme, no image
func TestRenderLeavesOut(t *testing.T) {
	_, html, err := defaultLetter(Letter{Year: 2027, Budget: 30}).Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "wishlist") {
		t.Error("wishlist line shown without a link")
	}
	_, html, _ = Letter{Year: 2027, Message: "{recipient}", Rules: " \n "}.Render()
	if strings.Contains(html, "Rules") || strings.Contains(html, "<img") {
		t.Errorf("empty rules or meme rendered:\n%s", html)
	}
}

// A javascript: link can't get into the email
func TestRenderUnsafeLinks(t *testing.T) {
	_, html, err := Letter{Year: 2027, Message: "{recipient}", Rules: "{wishlist}", WishlistURL: "javascript:alert(1)", MemeURL: "javascript:alert(2)"}.Render()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(html, "javascript:") {
		t.Error("unsafe URL rendered")
	}
}

func TestCheckContent(t *testing.T) {
	long := strings.Repeat("x", SubjectMax+1)
	cases := []struct {
		name                          string
		subject, message, rules, meme string
		ok                            bool
	}{
		{"defaults", DefaultSubject, DefaultMessage, DefaultRules, DefaultMemeURL, true},
		{"no rules or meme", "S", "{recipient}", "", "", true},
		{"empty subject", " ", DefaultMessage, "", "", false},
		{"long subject", long, DefaultMessage, "", "", false},
		{"two-line subject", "a\nBcc: x@example.com", DefaultMessage, "", "", false},
		{"no recipient", "S", "Dear {name}", "", "", false},
		{"bad meme", "S", "{recipient}", "", "ftp://x/meme.png", false},
	}
	for _, tc := range cases {
		if err := CheckContent(tc.subject, tc.message, tc.rules, tc.meme); (err == nil) != tc.ok {
			t.Errorf("%s: got %v", tc.name, err)
		}
	}
}

func TestBuildMessage(t *testing.T) {
	l := defaultLetter(Letter{Year: 2027, GiverName: "Marisha", ReceiverName: "Katya", Budget: 30})
	text, html, err := l.Render()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := buildMessage("santa@example.com", "Marisha <marisha@example.com>", l.FullSubject(), text, html)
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

	if _, err := buildMessage("santa@example.com", "not an email", "Hi", "", ""); err == nil {
		t.Error("bad recipient accepted")
	}
	if _, err := buildMessage("santa@example.com\r\nBcc: x@example.com", "a@example.com", "Hi", "", ""); err == nil {
		t.Error("header injection in sender accepted")
	}
}
