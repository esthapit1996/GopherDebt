# GopherDebt

A full-featured expense sharing and personal finance backend built with Go, Gin, and PostgreSQL. Deployed on Fly.io with Supabase as the managed database.

## Features

- **Group Expenses** — Create groups, add members, split expenses (equal, exact, percentage)
- **Settlements & Balances** — Track who owes whom, record payments, view debt overview
- **Expense Payments** — Partial repayments toward specific expenses
- **GopherStash** — Personal expense tracker with categories and spending summaries
- **GoWish** — Wishlist of things to buy (name, why, link, cost), personal or in shared wish groups (separate from debt groups)
- **GoCrumbs** — Monthly "what's left" calculator: German gross-to-net (Lohnsteuer, Soli, church tax, social insurance; employees and Werkstudenten) minus rent, savings and subscriptions. Up to 15 named pages per user and work type (e.g. one per month), no AI
- **Secret Santa** — Organizers only (`SANTA_ORGANIZERS`): one draw per year as one circle (nobody draws themselves, nobody just swaps), never last year's pairs, emailed to every participant (accounts not needed). Nobody can see the draw, the organizers included, except their own receiver. Each year's email (subject, message, rules, meme link) is edited in the app, can be previewed exactly as sent, and starts from the previous year's
- **Receipt Scanning** — AI-powered receipt parsing via OpenAI (default model `gpt-6-luna`)
- **Currency Conversion** — Live exchange rates and historical trend data
- **Suggestion Box** — Feature suggestions with voting, comments, and status tracking
- **Access Control** — Email whitelist/blacklist managed by the founder
- **Rate Limiting** — Per-IP rate limiting (strict for auth, normal for API)
- **Activity Feed** — Detailed group activity history
- **i18n Ready** — Backend supports the multilingual frontend (EN + IT)

## Setup

```bash
# Install dependencies
go mod tidy

# Build
go build -o gopherdebt .

# Run
./gopherdebt
```

## Environment Variables

| Variable | Required | Default | Description |
|----------|----------|---------|-------------|
| `DATABASE_URL` | No | — | Full PostgreSQL connection string (overrides `DB_PASSWORD`) |
| `DB_PASSWORD` | Yes* | — | Supabase DB password (*required if `DATABASE_URL` is not set) |
| `JWT_SECRET` | Yes | — | Secret key for JWT token signing (server refuses to start without it) |
| `PORT` | No | `8080` | Server port |
| `OPENAI_API_KEY` | No | — | OpenAI API key for receipt scanning (without it, the app uses on-device OCR) |
| `OPENAI_RECEIPT_MODEL` | No | `gpt-6-luna` | OpenAI model that reads receipts and, as a fallback, product pages for wish links |
| `AI_DAILY_RECEIPT_SCANS` | No | `20` | AI receipt scans per user per day (over it: on-device OCR); `0` turns AI scanning off |
| `SANTA_ORGANIZERS` | No | — | Comma-separated emails of the accounts that see Secret Santa. Unset: nobody (the feature is off). A Fly secret, so the emails stay out of this repo |
| `SANTA_SMTP_USER` | No | — | Gmail address that sends the Secret Santa emails. Without it (or the password), drawing and sending answer `503`. A wrong password answers `502` before anything is drawn |
| `SANTA_SMTP_PASSWORD` | No | — | That account's Gmail app password |
| `SANTA_SMTP_ADDR` | No | `smtp.gmail.com:465` | SMTP server (implicit TLS) |
| `SANTA_IMAP_ADDR` | No | `imap.gmail.com:993` | IMAP server (implicit TLS) where bounces to "Check addresses" are read, with the SMTP login |
| `AI_DAILY_WISH_LOOKUPS` | No | `50` | AI calls for wish links per user per day (page reading + name shortening; shop data is free and doesn't count). `0` turns the wish AI off (shop data only, long names cut at a word); fly.toml sets `0` for now |

## API Endpoints

### Public

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/` | API info & version |
| GET | `/health` | Health check (pings DB) |
| POST | `/api/register` | Register a new user (rate limited: 10/min) |
| POST | `/api/login` | Login and get JWT token (rate limited: 10/min) |

### Users (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/profile` | Get current user profile |
| GET | `/api/users` | Get all users |
| DELETE | `/api/users/:id` | Delete a user (founder only; anonymized as "Deleted user" so balances and history stay correct) |
| GET | `/api/debt-overview` | Get debt overview across all groups |
| GET | `/api/debt-overview/:userId` | Get debts with a specific user, per group, with the open expenses |
| GET | `/api/payment-history` | Get payment history |
| DELETE | `/api/payment-history` | Clear payment history |
| PUT | `/api/profile/theme` | Update theme preference |
| PUT | `/api/profile/avatar` | Update avatar |
| PUT | `/api/profile/language` | Update language preference |
| PUT | `/api/profile/password` | Change password |

### Groups (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/groups` | Create a new group |
| GET | `/api/groups` | Get user's groups (with balances, in the user's own order) |
| PUT | `/api/groups/order` | Save the user's own order of their groups (`group_ids`, first shows first) |
| GET | `/api/groups/:id` | Get group details |
| PUT | `/api/groups/:id` | Update a group |
| DELETE | `/api/groups/:id` | Delete a group (any member, once all balances are settled) |
| POST | `/api/groups/:id/members` | Add a member to group |
| DELETE | `/api/groups/:id/members/:memberID` | Remove a member |

### Expenses (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/groups/:id/expenses` | Create expense (equal/exact/percentage split) |
| GET | `/api/groups/:id/expenses` | Get group expenses |
| GET | `/api/groups/:id/expenses/unpaid` | Get unpaid expenses |
| GET | `/api/groups/:id/expenses/:expenseID` | Get expense details |
| DELETE | `/api/groups/:id/expenses/:expenseID` | Delete expense (payer only) |
| DELETE | `/api/groups/:id/expenses` | Clear all group expenses and settlements (every balance back to 0; group and members kept) |

### Expense Payments (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/expenses/:id/payments` | Record partial payment on expense |
| GET | `/api/expenses/:id/payments` | List payments for an expense |
| DELETE | `/api/payments/:paymentId` | Delete a payment |
| GET | `/api/groups/:id/expense-payment-statuses` | Batch: payment status for all group expenses |

### Settlements & Balances (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/groups/:id/settlements` | Record a settlement |
| GET | `/api/groups/:id/settlements` | Get group settlements |
| DELETE | `/api/groups/:id/settlements/:settlementID` | Delete a settlement |
| GET | `/api/groups/:id/balances` | Get who owes whom |
| GET | `/api/groups/:id/my-balance` | Get your balance |

### Activity (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/groups/:id/activities` | Activity feed for a group (last 50) |

### Suggestions (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/suggestions` | List all suggestions with vote counts |
| POST | `/api/suggestions` | Submit a feature suggestion |
| PUT | `/api/suggestions/:id` | Edit own suggestion |
| DELETE | `/api/suggestions/:id` | Delete own suggestion |
| POST | `/api/suggestions/:id/vote` | Upvote a suggestion |
| DELETE | `/api/suggestions/:id/vote` | Remove vote |
| GET | `/api/suggestions/:id/voters` | List voters |
| PUT | `/api/suggestions/:id/status` | Update suggestion status (founder only) |
| GET | `/api/suggestions/:id/comments` | Get comments |
| POST | `/api/suggestions/:id/comments` | Add comment |
| PUT | `/api/suggestions/:id/comments/:commentId` | Edit comment |
| DELETE | `/api/suggestions/:id/comments/:commentId` | Delete comment |

### Currency (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/currency/rates` | Get exchange rates for a base currency |
| GET | `/api/currency/convert` | Convert amount between currencies |
| GET | `/api/currency/history` | Historical rates for trend charts |

### Receipt Scanning (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| POST | `/api/receipt/scan` | Upload receipt image (max 14 MB) → AI extracts items & total |
| GET | `/api/receipt/config` | Whether AI scanning is available (`OPENAI_API_KEY` set) |

### GopherStash — Personal Expense Tracker (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/stash` | Get all personal expenses |
| POST | `/api/stash` | Add a personal expense |
| PUT | `/api/stash/:id` | Update a personal expense |
| DELETE | `/api/stash/:id` | Delete a personal expense |
| GET | `/api/stash/summary` | Get total spent + category breakdown |
| DELETE | `/api/stash` | Clear all personal expenses |

### GoWish — Personal Wishlist (Protected)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/wish` | Get all wishlist items (newest first) |
| POST | `/api/wish/lookup` | Read a product link (`{"url"}`) → `{status, name, price, currency, source}` to fill in the Add wish form |
| POST | `/api/wish` | Add a wishlist item |
| PUT | `/api/wish/:id` | Update a wishlist item |
| DELETE | `/api/wish/:id` | Delete a wishlist item |

### GoWish — Shared Wish Groups (Protected, members only)

Separate from debt groups. Each member has their own section of wishes in the group (the wishes they added). Every member can rename the group, add/remove members, and edit/delete any wish. When a member leaves or is removed, their wishes in that group are deleted; when the last member leaves, the group is deleted. Non-members get `404`.

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/wish-lists` | Groups I'm a member of (with members, item count, total cost) |
| POST | `/api/wish-lists` | Create a group (`{"name", "description", "emoji", "member_ids"}`, same options as a debt group); creator is always a member |
| GET | `/api/wish-lists/:id` | Get a group with its members |
| PUT | `/api/wish-lists/:id` | Edit a group's name, description and icon |
| POST | `/api/wish-lists/:id/members` | Add a member (`{"user_id"}`) |
| DELETE | `/api/wish-lists/:id/members/:userId` | Remove a member (and their wishes in the group), or leave (own ID); returns `{"list_deleted"}` |
| GET | `/api/wish-lists/:id/items` | Wishes in the group (each with `added_by`) |
| POST | `/api/wish-lists/:id/items` | Add a wish (same body as `/api/wish`) |
| PUT | `/api/wish-lists/:id/items/:itemId` | Edit a wish |
| DELETE | `/api/wish-lists/:id/items/:itemId` | Delete a wish |

### GoCrumbs — Monthly Budget Calculator (Protected)

Budgets are saved as **pages**: each has a name the user picks (e.g. "January" or "After the raise") and a work type that is fixed when it is created. A user can have up to 15 pages per work type (15 employee, 15 Werkstudent). Pages store inputs only; net pay and "left" are recalculated on every request, using the latest supported tax year (shown as `tax_year` in the result). Another user's page is a `404`.

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/gocrumbs/pages` | My pages, both work types, oldest first (`id`, `name`, `work_type`, `updated_at`) |
| POST | `/api/gocrumbs/pages` | Create a page (`name` + the inputs below; must be calculable). `409` when that work type already has 15 pages or the name is taken |
| GET | `/api/gocrumbs/pages/:id` | Get one page with all its inputs |
| PUT | `/api/gocrumbs/pages/:id` | Save or rename a page. Changing `work_type` is a `400`; a name already used in that work type is a `409` |
| DELETE | `/api/gocrumbs/pages/:id` | Delete a page |
| POST | `/api/gocrumbs/calculate` | Calculate net pay and what's left for the given inputs, without saving |
| GET / PUT | `/api/gocrumbs` | **Deprecated**: the old single profile, kept only until the frontend uses pages. Its data was copied once into a page named "My budget" |

### Secret Santa (Protected, organizers only)

Only accounts whose email is in `SANTA_ORGANIZERS` get through; everyone else gets `404`, and `/api/profile` and `/api/login` return `can_secret_santa` so the menu only shows it to organizers. Participants are a name and an email each, and need no account. A year is `draft` (editable), then `sent` (drawn, emailed and locked), or `recorded` (a past draw typed in). The draw makes one circle and avoids every pair of the latest earlier `sent` or `recorded` year. The pairs are never returned: `my_recipient` is only the caller's own receiver.

Each year has its own email: `subject`, `message`, `rules` (one per line, sent as a list under "Rules") and `meme_url` (empty: no image). They may use `{name}` (the giver), `{recipient}`, `{year}`, `{budget}` and `{wishlist}` (the "Link to Wishlist" link; a rules line with it is left out when there's no link). The message must contain `{recipient}`; the subject is one line of at most 150 characters. Typed text is escaped, never HTML. Texts left out of a request get the defaults, which are what the app sent before they became editable (`GET /api/santa/defaults`).

Before the draw, addresses are checked twice. Saving a year refuses a domain that looks like a typo of a big provider's or takes no email. **Check addresses** then sends everyone a short notice with no names in it; an address that doesn't exist bounces it to the sending account, whose inbox the app reads (`POST /api/santa/bounces/scan`). A bounced address shows with the server's answer, and Draw & send refuses until it's fixed.

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/santa/defaults` | The default email texts (`subject`, `message`, `rules`, `meme_url`) a first year starts with |
| POST | `/api/santa/preview` | Render one letter exactly as it would be sent, from unsaved texts: `year`, `budget`, `wishlist_url`, the four texts, `giver_name`, `giver_email`, `recipient_name`. Returns `from`, `to`, `subject`, `html`, `text`. Nothing is drawn, saved or sent |
| GET | `/api/santa/events` | Every year, newest first, with participants (`emailed_at` and the address check: `address_status` `unchecked`/`pending`/`ok`/`bounced`, `address_checked_at`, `address_bounce`), its email texts and `my_recipient` |
| POST | `/api/santa/events` | Create a draft year: `year`, `budget` (€), `wishlist_url` (optional, http/https), the email texts (optional, see above), `participants` (3–30, `name` + `email`, emails unique). `400` for a domain that looks like a typo of a big provider's (`gmial.com`) or takes no email (`gmail.con`); the same on edit. `409` when the year exists |
| POST | `/api/santa/events/record` | Record a past draw: as above, plus each participant's `gives_to` (an email). Everyone gives and receives exactly once |
| PUT | `/api/santa/events/:id` | Edit a draft year, email texts included (`409` once sent or recorded, so a resend matches what everyone got) |
| DELETE | `/api/santa/events/:id` | Delete a year (any status) |
| GET | `/api/santa/organizers` | Who a test send can go to: each organizer's `email` and `name` (their account's name, or the email without an account) |
| POST | `/api/santa/events/:id/test-send` | Dry run: a throwaway draw, every letter emailed with a `[TEST]` subject to one organizer, `to` (optional; default the caller). Anyone else is a `400`, so a made-up pair never reaches a participant. Last year's pairs can come up, so test sends can't reveal last year's draw. Nothing is saved |
| POST | `/api/santa/events/:id/check-addresses` | Email each participant of a draft whose address is unchecked or bounced a short notice with no names ("You're in Secret Santa <year>"). An address that doesn't exist bounces it. Returns the year, `sent` and `failed` |
| POST | `/api/santa/bounces/scan` | Read the sending account's inbox (IMAP, read-only) for bounces to checks still waiting and record them. Returns `read` (false when nothing waited) and `bounced` |
| POST | `/api/santa/events/:id/send` | Draw, lock and email everyone. Returns the year and `failed` (names whose email didn't go out). `409` when no draw avoids last year's pairs or an address bounced, `502` (nothing drawn) when the email login fails |
| POST | `/api/santa/events/:id/participants/:participantId/resend` | Email one participant of a sent year again, same receiver |

### Access Control (Protected, Founder Only)

| Method | Endpoint | Description |
|--------|----------|-------------|
| GET | `/api/whitelist` | Get whitelisted emails |
| POST | `/api/whitelist` | Add email to whitelist |
| DELETE | `/api/whitelist/:id` | Remove from whitelist |
| GET | `/api/blacklist` | Get blacklisted emails |
| POST | `/api/blacklist` | Add email to blacklist |
| DELETE | `/api/blacklist/:id` | Remove from blacklist |
| POST | `/api/admin/reset-finances` | Clear all expenses, payments and settlements (keeps users and groups) |

## Request Examples

### Register
```json
POST /api/register
{
  "email": "user@example.com",
  "password": "password123",
  "name": "John Doe"
}
```

### Login
```json
POST /api/login
{
  "email": "user@example.com",
  "password": "password123"
}
```

### Create Group
```json
POST /api/groups
Authorization: Bearer <token>
{
  "name": "Roommates",
  "description": "Shared apartment expenses"
}
```

### Create Expense (Equal Split)
```json
POST /api/groups/1/expenses
Authorization: Bearer <token>
{
  "amount": 60.00,
  "description": "Dinner",
  "split_type": "equal"
}
```

### Create Expense (Exact Split)
```json
POST /api/groups/1/expenses
Authorization: Bearer <token>
{
  "amount": 100.00,
  "description": "Groceries",
  "split_type": "exact",
  "split_with": [
    {"user_id": 1, "amount": 50.00},
    {"user_id": 2, "amount": 30.00},
    {"user_id": 3, "amount": 20.00}
  ]
}
```

### Create Expense (Percentage Split)
```json
POST /api/groups/1/expenses
Authorization: Bearer <token>
{
  "amount": 100.00,
  "description": "Utilities",
  "split_type": "percentage",
  "split_with": [
    {"user_id": 1, "amount": 50},
    {"user_id": 2, "amount": 30},
    {"user_id": 3, "amount": 20}
  ]
}
```

### Record Settlement
```json
POST /api/groups/1/settlements
Authorization: Bearer <token>
{
  "paid_to": 2,
  "amount": 25.00
}
```

### Add Personal Expense (GopherStash)
```json
POST /api/stash
Authorization: Bearer <token>
{
  "amount": 12.50,
  "description": "Coffee beans",
  "category": "food"
}
```

### Add Wishlist Item (GoWish)
```json
POST /api/wish
Authorization: Bearer <token>
{
  "name": "Mechanical keyboard",
  "why": "Typing on the laptop keyboard hurts",
  "link": "https://example.com/keyboard",
  "cost": 149.99
}
```
Only `name` is required (max 64 chars). `why` (max 128 chars), `link` and `cost` are optional; `link` must be an `http(s)://` URL and `cost` must be > 0 when set.

### Create a GoCrumbs Page
```json
POST /api/gocrumbs/pages
Authorization: Bearer <token>
{
  "name": "January",
  "work_type": "fte",
  "gross_amount": 4000,
  "gross_period": "month",
  "side_gross": 0,
  "ws_hourly_wage": 0,
  "ws_hours": 0,
  "ws_hours_period": "month",
  "steuerklasse": 1,
  "church_tax": false,
  "bundesland": "NW",
  "children": 0,
  "under_23": false,
  "zusatzbeitrag": 2.9,
  "rent": 900,
  "savings": 300,
  "subscriptions": [{ "name": "Netflix", "amount": 12.99, "category": "media" }],
  "custom_expenses": [{ "name": "Phone", "amount": 20 }],
  "extra_pay": [
    { "name": "On-call", "amount": 500 },
    { "name": "Sunday surcharge", "amount": 150, "tax_free": true }
  ]
}
```
`name` is required, 1-40 characters after trimming, and unique per user and work type (ignoring case). `PUT /api/gocrumbs/pages/:id` takes the same body. `work_type` is `fte` or `werkstudent`, can't change after the page is created, and decides which income fields count: an employee earns `gross_amount` (with `side_gross` and `extra_pay`), a Werkstudent earns `ws_hourly_wage` × `ws_hours` (`ws_hours_period` is `month` or `week`; a week counts as 52/12 per month) and has no side income or extra pay. Both sets are stored and must be calculable. `gross_period` is `month` or `year`; every other amount is EUR per month. `bundesland` is the two-letter code, `zusatzbeitrag` the health insurer's rate in % (0-10). At most 50 expense lines in total and 20 `extra_pay` lines, names up to 60 characters. `extra_pay` is flat monthly pay on top of the salary (e.g. on-call): taxable and subject to social insurance like salary, or paid out in full when `tax_free` is true. `POST /api/gocrumbs/calculate` takes the same body and returns the breakdown: `gross` (incl. tax-free extras), `extra_taxable`, `extra_free`, `rv`, `av`, `kv`, `pv`, `lohnsteuer`, `soli`, `kirchensteuer`, `net`, `expenses`, `left`, the rates and `notes`.

### Scan Receipt
```
POST /api/receipt/scan
Authorization: Bearer <token>
Content-Type: multipart/form-data

image: <receipt image file>
```
Max 14 MB (413 if larger), to keep server memory bounded. JPEG, PNG, WEBP or GIF only (415 otherwise). At most 2 scans run at once (429 if busy).

## Project Structure

```
├── main.go                # Entry point, router, middleware setup
├── Dockerfile             # Multi-stage Docker build
├── fly.toml               # Fly.io deployment config
├── db/
│   ├── migrations.go      # Database schema & migrations
│   ├── security.go        # Supabase REST API lockdown + case-insensitive unique emails
│   ├── users.go           # User CRUD
│   ├── groups.go          # Group CRUD
│   ├── expenses.go        # Expense CRUD
│   ├── settlements.go     # Settlements + balance calculation
│   ├── expense_payments.go # Partial expense payments
│   ├── activity.go        # Activity logging
│   ├── suggestions.go     # Suggestion box
│   ├── stash.go           # GopherStash personal expenses
│   ├── wish.go            # GoWish personal wishlist
│   ├── wish_lists.go      # GoWish shared wish groups
│   ├── gocrumbs.go        # GoCrumbs single profile (deprecated), expense + extra pay lines
│   ├── gocrumbs_pages.go  # GoCrumbs pages (15 per work type) + one-time copy of the old profiles
│   ├── gocrumbs_pages_test.go # GoCrumbs pages against a real Postgres (opt-in, see Testing)
│   ├── santa.go           # Secret Santa years, participants and the stored draw
│   ├── access_control.go  # Email whitelist/blacklist
│   └── retry.go           # Generic retry with backoff for transient DB errors
├── handlers/
│   ├── users.go           # Auth & user profile endpoints
│   ├── groups.go          # Group endpoints
│   ├── expenses.go        # Expense endpoints
│   ├── settlements.go     # Settlement & balance endpoints
│   ├── expense_payments.go # Payment endpoints
│   ├── activity.go        # Activity feed endpoints
│   ├── suggestions.go     # Suggestion box endpoints
│   ├── currency.go        # Currency conversion (cached external APIs)
│   ├── stash.go           # GopherStash endpoints
│   ├── wish.go            # GoWish personal endpoints
│   ├── wish_lookup.go     # Product link → name/price (shop data first, OpenAI fallback, SSRF-safe)
│   ├── ai_guard.go        # AI guardrails: daily per-user limits, token usage log, lookup cache
│   ├── wish_lists.go      # GoWish shared group endpoints
│   ├── gocrumbs.go        # GoCrumbs endpoints (calculate + deprecated single profile)
│   ├── gocrumbs_pages.go  # GoCrumbs page endpoints
│   ├── santa.go           # Secret Santa endpoints (organizers only)
│   ├── access_control.go  # Whitelist/blacklist (founder only)
│   ├── receipt.go         # AI receipt scanning via OpenAI
│   ├── handlers_test.go   # Handler tests
│   ├── stash_test.go      # GopherStash tests
│   ├── wish_test.go       # GoWish tests
│   ├── wish_lists_test.go # GoWish shared group tests
│   ├── gocrumbs_test.go   # GoCrumbs validation + calculate endpoint tests
│   ├── gocrumbs_pages_test.go # GoCrumbs page validation
│   └── receipt_test.go    # Receipt scan limits + OpenAI request/errors (fake server)
├── gocrumbs/              # GoCrumbs engine: German gross-to-net, pure functions (see gocrumbs/gocrumbs_readme.md)
│   ├── params.go          # Tax-year constants (2026)
│   ├── tariff.go          # § 32a EStG income tax tariff
│   ├── lohnsteuer.go      # Port of the BMF Programmablaufplan (Lohnsteuer, Soli, Kirchensteuer base)
│   ├── social.go          # Employee social insurance, Midijob, Werkstudent
│   ├── calc.go            # Calculate(Input) → Result
│   └── testdata/          # The BMF's official check tables, used as test reference
├── santa/                 # Secret Santa: the draw, the email, address checks, organizer check (see santa/santa_readme.md)
│   ├── draw.go            # One random circle, avoiding banned pairs
│   ├── mail.go            # The letter (text + HTML) and the SMTP sender
│   ├── notice.go          # The address check's short email (no names)
│   ├── bounces.go         # Reads bounces from the inbox (IMAP)
│   ├── domain.go          # Does a domain take email; typo look-alikes
│   └── access.go          # IsOrganizer (SANTA_ORGANIZERS)
├── middleware/
│   ├── auth.go            # JWT authentication
│   ├── active_user.go     # Rejects deleted/blacklisted accounts, outdated tokens
│   ├── rate_limit.go      # Per-IP rate limiting
│   └── auth_test.go       # Auth middleware tests
└── models/
    └── models.go          # All data structures & request/response models
```

## Testing

```bash
go test ./...
```

Over 100 tests covering authentication, group operations, expense validation, GopherStash, GoWish (personal + shared) and GoCrumbs validation, the GoCrumbs tax engine (checked against the BMF's official reference tables), the Secret Santa draw and email, and middleware.

The database tests in `db/` (GoCrumbs pages, groups, debt overview, settlements, Secret Santa) need a real PostgreSQL and are skipped without one. They **wipe** the database they get, so they only run against a database whose name ends in `_test`:

```bash
createdb gopherdebt_test
GOPHERDEBT_TEST_DATABASE_URL='postgres://localhost/gopherdebt_test?sslmode=disable' go test ./db
```

CI (`.github/workflows/ci.yml`) runs `go vet`, all tests (with a Postgres 17 service, so the `db/` tests run too) and `go build` on every pull request to `main`.

## Deployment

Deployed on **Fly.io** with a multi-stage Docker build. Database hosted on **Supabase** (PostgreSQL).

Merging to `main` deploys automatically (`.github/workflows/fly-deploy.yml`); it can also be started by hand from the Actions tab, or with:

```bash
fly deploy
```

### Dependency updates

Dependabot (`.github/dependabot.yml`) checks weekly and opens one grouped PR per ecosystem: Go modules, GitHub Actions and the Docker base images.

A Go modules PR merges itself once CI passes, and CI then starts the Fly deploy, when it only holds:
- patch bumps, or
- minor bumps of `golang.org/x/*`. These Go team modules are on v0.x, so every release counts as minor.

Everything else waits for a review: other minor and major bumps, Actions and Docker. A merge made with `GITHUB_TOKEN` doesn't trigger push workflows, so the Release workflow doesn't run for these merges.
