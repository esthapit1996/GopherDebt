# 🎅 Secret Santa (`santa/`)

The draw, the email, the address check and the organizer check. Pure Go with no DB or HTTP; `handlers/santa.go` and `db/santa.go` use it.

---

## 📁 Files

| File | Purpose |
|------|---------|
| `draw.go` | `Draw`: one random circle through everyone, avoiding banned pairs; `NewRand` |
| `mail.go` | `Letter` (subject, plain text + HTML bodies from the year's texts), `CheckContent`, the default texts and `Mailer` (SMTP with implicit TLS) |
| `notice.go` | `Notice`: the short email "Check addresses" sends before the draw (no names) |
| `bounces.go` | `Inbox` (reads bounces over IMAP), `ParseBounce`, `CheckWait`, `CheckValidFor` |
| `domain.go` | `CanReceiveMail` (DNS), `LikelyTypo` (gmial.com → gmail.com), `EmailDomain` |
| `access.go` | `IsOrganizer`: is this email in `SANTA_ORGANIZERS` |
| `bounces_test.go` | Bounce parsing (Gmail's report, delays, the header fallback), the notice, typo domains |
| `santa_test.go` | Draw shape, fairness, last year's pairs, letter rendering and escaping, text checks, MIME message |
| `testdata/letter_*.html` | Emails rendered by the code from before the texts became editable; the defaults must still give the same |

---

## 🎲 The draw

`Draw(n, banned, rng)` shuffles the participants and links each to the next, with the last linking back to the first. That makes **one circle**, so:

- nobody draws themselves,
- no two people just swap gifts (A → B and B → A),
- each giver is equally likely to get any other person (`TestDrawIsFair`).

A circle that uses a banned pair (in practice: any pair from last year) is thrown away and drawn again, up to 10,000 times. With 6 people and last year's 6 pairs banned, about 1 circle in 4 is valid, so `ErrNoValidDraw` only comes back when no valid circle exists (e.g. 3 people with too much banned). `NewRand` seeds ChaCha8 from `crypto/rand`, so a draw can't be predicted.

Limits: `MinParticipants` (3) and `MaxParticipants` (30).

---

## ✉️ The email

`Letter{Year, GiverName, GiverEmail, ReceiverName, Budget, WishlistURL, Subject, Message, Rules, MemeURL, Test}`. Subject, message, rules and meme link are each year's texts, edited by the organizers. The email is always built the same way:

1. the coloured "SECRET SANTA <year>" title,
2. the message,
3. "Rules:" with each non-blank rules line as a `- ` bullet (left out when there are no rules),
4. the meme, 300×158 (left out when there's no link).

Placeholders, filled in per letter: `{name}` (the giver) and `{recipient}`, bold italic in the HTML as always; `{year}`; `{budget}`; `{wishlist}`, which becomes the "Link to Wishlist" link. A rules line containing `{wishlist}` is left out when there's no wishlist link.

- `Render()` gives the plain-text and HTML bodies. Typed text is escaped (`&`, `<`, `>`; line breaks become `<br>`), so it can never be HTML, and links that aren't http(s) (e.g. `javascript:`) are dropped.
- `FullSubject()` is the subject with placeholders filled in, and `[TEST]` in front for test letters, which also carry a banner naming who the real letter would go to.
- `CheckContent(subject, message, rules, meme_url)` is what the API accepts: a one-line subject of 1–150 characters, a message containing `{recipient}`, message and rules of at most 2000 characters each, and an http(s) meme link or none.
- `DefaultSubject`, `DefaultMessage`, `DefaultRules` and `DefaultMemeURL` are what the app sent before the texts became editable. `TestRenderDefaultsUnchanged` compares them with `testdata/`.
- `Mailer.SendNotice(to, notice)` sends the address check's `Notice` the same way.
- `Mailer.Send(to, letter)` builds a `multipart/alternative` message (quoted-printable, UTF-8 subject) and sends it over TLS to `SANTA_SMTP_ADDR` (default `smtp.gmail.com:465`) as `SANTA_SMTP_USER` with `SANTA_SMTP_PASSWORD` (a Gmail app password). Each send has a 30 s deadline.
- `Mailer.Check()` only logs in and out, sending nothing. The handler calls it before every send, so a wrong password stops a year from being drawn and locked with nobody emailed.
- `MailerFromEnv()` returns nil when the user or password is missing; the handler then answers `503`. `FromHeader(address)` is how the sender shows (`"Secret Santa" <address>`), in the email and in the preview.

---

## 📬 Checking addresses

A typo in an address isn't refused by Gmail: it takes the email and bounces it a moment later, so the app would think it went out. Two checks catch typos before the draw:

1. **When a year is saved**, `LikelyTypo(domain)` refuses a domain one typo away from a big provider's (`gmial.com` → "did you mean gmail.com?"), since some of those exist and take mail. Then `CanReceiveMail(ctx, domain)` looks the domain up: MX records, or an address (the implicit MX). A domain that doesn't exist or has a null MX (`gmail.con`, `example.com`) is refused; a lookup that can't tell (a timeout) lets it through. A typo before the @ passes both.
2. **"Check addresses"** sends each person a `Notice`: "You're in Secret Santa <year>", their own name and nothing else, so it gives nothing away. An address that doesn't exist bounces it to the sending account's inbox. `Inbox.Bounces(since)` reads that inbox over IMAP (`SANTA_IMAP_ADDR`, default `imap.gmail.com:993`, same login as `Mailer`, read-only: nothing is marked read or moved), finds messages from `mailer-daemon` or `postmaster`, and `ParseBounce` takes each recipient whose delivery-status report says `Action: failed` (delays don't count), falling back to Gmail's `X-Failed-Recipients` header. The reason is the server's `Diagnostic-Code`, cut to 300 characters.

An address counts as working once the inbox was read `CheckWait` (2 minutes) after its notice with no bounce; Gmail and most servers bounce within seconds. A check older than `CheckValidFor` (60 days) counts as none.

---

## 🔐 Who sees it

`Organizers()` lists the comma-separated `SANTA_ORGANIZERS`, trimmed and lowercase, and `IsOrganizer(email)` checks an email against them, ignoring case and spaces. Organizers are also the only people a test send can go to. Unset means nobody. The list lives in a Fly secret rather than in code, because this repo is public.
