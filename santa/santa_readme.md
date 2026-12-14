# 🎅 Secret Santa (`santa/`)

The draw, the email and the organizer check. Pure Go with no DB or HTTP; `handlers/santa.go` and `db/santa.go` use it.

---

## 📁 Files

| File | Purpose |
|------|---------|
| `draw.go` | `Draw`: one random circle through everyone, avoiding banned pairs; `NewRand` |
| `mail.go` | `Letter` (subject, plain text + HTML bodies) and `Mailer` (SMTP with implicit TLS) |
| `access.go` | `IsOrganizer`: is this email in `SANTA_ORGANIZERS` |
| `santa_test.go` | Draw shape, fairness, last year's pairs, letter escaping, MIME message |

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

`Letter{Year, GiverName, GiverEmail, ReceiverName, Budget, WishlistURL, Test}`:

- `Render()` gives the plain-text and HTML bodies. HTML uses `html/template`, so names are escaped and an unsafe link (e.g. `javascript:`) can't get in.
- The HTML ends with the Christmas meme (`MemeURL`, 300×158), as the old script's emails did.
- `Subject()` is `Secret Santa 🎅🏻✨`, with `[TEST]` in front for test letters, which also carry a banner naming who the real letter would go to.
- `Mailer.Send(to, letter)` builds a `multipart/alternative` message (quoted-printable, UTF-8 subject) and sends it over TLS to `SANTA_SMTP_ADDR` (default `smtp.gmail.com:465`) as `SANTA_SMTP_USER` with `SANTA_SMTP_PASSWORD` (a Gmail app password). Each send has a 30 s deadline.
- `MailerFromEnv()` returns nil when the user or password is missing; the handler then answers `503`.

---

## 🔐 Who sees it

`IsOrganizer(email)` compares, ignoring case and spaces, with the comma-separated `SANTA_ORGANIZERS`. Unset means nobody. The list lives in a Fly secret rather than in code, because this repo is public.
