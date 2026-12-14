# 📦 Database Layer (`db/`)

This folder contains all database operations for GopherDebt. Each file handles CRUD operations for a specific domain.

---

## 📚 Libraries Used

| Library | Import Path | Purpose |
|---------|-------------|---------|
| `database/sql` | `database/sql` | Go's standard SQL database interface |
| `models` | `gopherdebt/models` | Our data structures (User, Group, Expense, etc.) |

---

## 📁 Files Overview

| File | Purpose |
|------|---------|
| `users.go` | User authentication and profile management |
| `groups.go` | Group creation, membership, and retrieval |
| `expenses.go` | Expense creation, splits, and queries |
| `settlements.go` | Direct payments between users + balance calculation |
| `expense_payments.go` | Partial payments toward specific expenses |
| `activity.go` | Activity logging for group history |
| `suggestions.go` | Suggestion box with voting and comments |
| `stash.go` | GopherStash personal expense tracking |
| `wish.go` | GoWish personal wishlist |
| `wish_lists.go` | GoWish shared wish groups |
| `gocrumbs.go` | GoCrumbs single budget profile (deprecated, replaced by pages), expense lines and extra pay lines |
| `gocrumbs_pages.go` | GoCrumbs pages (named budgets, 15 per work type) and the one-time copy of the old profiles into pages |
| `santa.go` | Secret Santa years, participants and the stored draw |
| `access_control.go` | Email whitelist/blacklist management |
| `retry.go` | Generic retry with backoff for transient DB errors |
| `migrations.go` | Database schema creation and updates |
| `security.go` | Locks Supabase's REST API out of the app tables; case-insensitive unique emails |
| `ai_usage.go` | Per-user daily AI call counts (`TakeAIQuota`) |

---

## 🔧 users.go

### Variables

| Variable | Type | Purpose |
|----------|------|---------|
| `ErrNotFound` | `error` | Returned when a database record doesn't exist |
| `ErrDuplicate` | `error` | Returned when trying to create a duplicate record |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateUser` | `db *sql.DB, email, passwordHash, name string` | `*models.User, error` | Creates a new user with defaults (theme `darkknight`, language `en`) |
| `GetUserByEmail` | `db *sql.DB, email string` | `*models.User, error` | Finds user by email, ignoring letter case (oldest account wins if case variants exist); used for login and the register duplicate check |
| `GetUserByID` | `db *sql.DB, id int` | `*models.User, error` | Finds user by their ID |
| `GetAllUsers` | `db *sql.DB` | `[]models.User, error` | Returns all users except deleted ones (for member selection) |
| `UpdateUserTheme` | `db *sql.DB, userID int, theme string` | `error` | Updates user's theme preference |
| `UpdateUserPassword` | `db *sql.DB, userID int, newPasswordHash string` | `int, error` | Sets the password and bumps `token_version` (logs out other sessions); returns the new version |
| `GetSessionState` | `db *sql.DB, userID int` | `tokenVersion int, active bool, err error` | Used by `middleware.ActiveUser` on every request. `active` is false if the account is deleted or its email is blacklisted |
| `DeleteUser` | `db *sql.DB, userID int` | `error` | Anonymizes the account (see `handlers_readme.md`, "Deleting a user"); `ErrNotFound` if already deleted |

---

## 🔧 groups.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateGroup` | `db, name, description, emoji string, createdBy int` | `*models.Group, error` | Creates group and adds creator as first member (uses transaction) |
| `GetGroupByID` | `db *sql.DB, groupID int` | `*models.Group, error` | Gets group details with all members |
| `GetUserGroups` | `db *sql.DB, userID int` | `[]models.Group, error` | Gets all groups a user belongs to, in their own order (`sort_order`; unordered groups first, newest first) |
| `SetGroupOrder` | `db *sql.DB, userID int, groupIDs []int` | `error` | Saves the user's order of their groups (`group_members.sort_order`); IDs of groups they aren't in are ignored |
| `AddGroupMember` | `db *sql.DB, groupID, userID int` | `error` | Adds a user to a group |
| `RemoveGroupMember` | `db *sql.DB, groupID, userID int` | `error` | Removes a user from a group |
| `GetGroupMembers` | `db *sql.DB, groupID int` | `[]models.User, error` | Lists all members of a group |
| `IsGroupMember` | `db *sql.DB, groupID, userID int` | `bool, error` | Checks if user is in group |

---

## 🔧 expenses.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateExpense` | `db, groupID, paidBy int, amount float64, description, splitType string, splits []ExpenseSplitInput` | `*models.Expense, error` | Creates expense with splits (transaction) |
| `GetExpenseByID` | `db *sql.DB, expenseID int` | `*models.Expense, error` | Gets expense with payer info and splits |
| `GetGroupExpenses` | `db *sql.DB, groupID int` | `[]models.Expense, error` | Lists all expenses in a group |
| `GetExpenseSplits` | `db *sql.DB, expenseID int` | `[]models.ExpenseSplit, error` | Gets how an expense is split |
| `DeleteExpense` | `db *sql.DB, expenseID int` | `error` | Deletes an expense (cascades to splits) |
| `ClearGroupFinances` | `db *sql.DB, groupID int` | `expenses, settlements int64, err error` | Deletes all of a group's expenses (splits and expense payments cascade) **and** settlements in one transaction, so every balance ends at 0. Settlements must go too, or they'd show up as new debts |

---

## 🔧 settlements.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateSettlement` | `db, groupID, paidBy, paidTo int, amount float64` | `*models.Settlement, error` | Records a direct payment between users |
| `GetGroupSettlements` | `db *sql.DB, groupID int` | `[]models.Settlement, error` | Lists all settlements in a group |
| `CalculateGroupBalances` | `db *sql.DB, groupID int` | `[]models.Balance, error` | **The brain!** Calculates who owes whom: nets each member's balance, then pairs debtors with creditors, both sorted by amount (largest first) and user ID (`splitNetBalances`), so the same group always gives the same pairs |
| `GetUserBalanceInGroup` | `db *sql.DB, groupID, userID int` | `float64, error` | Gets single user's balance in a group |
| `GetDebtOverview` | `db *sql.DB, userID int` | `[]DebtOverviewItem, error` | User's debts per other user across all groups, summed from each group's `CalculateGroupBalances` (via `userGroupDebts`), so the dashboard matches the group pages. Largest amount first |
| `GetDebtDetails` | `db *sql.DB, userID, otherUserID int` | `[]DebtDetailItem, error` | What the two users owe each other per group (type `group`), from the same group balances, so the lines add up to the overview row. Each group also lists its open expenses between the two (`openExpensesBetween`), newest first, with what is left of each share after payments. They add up to the group amount unless the group's simplification routes debts through other members |
| `GetPaymentHistory` | `db *sql.DB, userID int` | `[]PaymentHistoryItem, error` | Payments made/received by the user, after their `history_cleared_at` |
| `ClearPaymentHistory` | `db *sql.DB, userID int` | `error` | Sets `users.history_cleared_at` to now. Hides history for that user only; never deletes settlements or payments |

### Balance Calculation Logic
```
For each expense:
  - payer gets +split_amount (they're owed)
  - each split member gets -split_amount (they owe)

For each settlement:
  - payer gets +amount
  - receiver gets -amount

For each expense_payment:
  - payer gets +amount
  - expense owner gets -amount
```

---

## 🔧 expense_payments.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateExpensePayment` | `db, expenseID, paidBy int, amount float64, note string` | `*models.ExpensePayment, error` | Records partial payment on an expense |
| `GetExpensePayments` | `db *sql.DB, expenseID int` | `[]models.ExpensePayment, error` | Lists all payments for an expense |
| `GetTotalPaymentsForExpense` | `db, expenseID, userID int` | `float64, error` | How much a user has paid on an expense |
| `GetAllPaymentsForExpense` | `db *sql.DB, expenseID int` | `float64, error` | Total paid by everyone on an expense |
| `DeleteExpensePayment` | `db *sql.DB, paymentID int` | `error` | Deletes a payment record |
| `GetExpensePaymentByID` | `db *sql.DB, paymentID int` | `*models.ExpensePayment, error` | Gets a single payment by ID |

---

## 🔧 activity.go

### Constants

| Constant | Value | When Used |
|----------|-------|-----------|
| `ActivityExpenseCreated` | `"expense_created"` | New expense added |
| `ActivityExpenseDeleted` | `"expense_deleted"` | Expense removed |
| `ActivitySettlement` | `"settlement"` | Direct payment made |
| `ActivityPayment` | `"payment"` | Expense payment made |
| `ActivityMemberAdded` | `"member_added"` | User joined group |
| `ActivityMemberRemoved` | `"member_removed"` | User left group |
| `ActivityGroupCreated` | `"group_created"` | New group created |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `LogActivity` | `db, groupID, userID int, actionType, description string, amount *float64, relatedUserID *int` | `error` | Records an activity event |
| `GetGroupActivities` | `db *sql.DB, groupID, limit int` | `[]models.Activity, error` | Gets activity feed for a group |

---

## 🔧 migrations.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `RunMigrations` | `db *sql.DB` | `error` | Creates all tables and indexes if they don't exist, runs `copyGoCrumbsProfilesToPages`, then `lockDownPublicAPI` and `ensureUniqueEmailIgnoringCase` |

### Tables Created

| Table | Purpose |
|-------|---------|
| `users` | User accounts (email, password_hash, name, theme) |
| `groups` | Expense sharing groups (name, description, emoji) |
| `group_members` | Many-to-many: which users are in which groups, plus each member's own `sort_order` of their groups |
| `expenses` | Individual expenses (amount, description, who paid) |
| `expense_splits` | How each expense is divided among users |
| `settlements` | Direct payments between users |
| `expense_payments` | Partial payments toward specific expenses |
| `activity_log` | History of all actions in a group |
| `suggestions` | User feature suggestions |
| `suggestion_votes` | Anonymous voting on suggestions |
| `suggestion_comments` | Comments on suggestions |
| `stash_expenses` | GopherStash personal expenses |
| `wish_items` | GoWish wishes (`list_id` NULL = personal, set = in a shared group) |
| `wish_lists` | GoWish shared wish groups |
| `wish_list_members` | Members of each shared wish group |
| `ai_usage` | AI calls per user, day and kind (`receipt`, `wish`), for the daily limits; rows older than 30 days are deleted at boot |
| `gocrumbs_profiles` | One GoCrumbs budget profile per user (inputs only: work type, gross, tax class, church tax, Bundesland, children, Zusatzbeitrag, rent, savings, and the Werkstudent's `ws_hourly_wage`, `ws_hours`, `ws_hours_period`). Employee and Werkstudent income have separate columns, so switching work type overwrites neither. The `ws_*` columns are added with `ADD COLUMN IF NOT EXISTS`. CHECK constraints mirror the API's ranges |
| `gocrumbs_expenses` | A profile's named monthly expense lines (`kind` = `subscription` or `custom`, with `position`) |
| `gocrumbs_extra_pay` | A profile's flat monthly extra pay lines, e.g. on-call (`name`, `amount`, `tax_free`, with `position`) |
| `gocrumbs_pages` | GoCrumbs pages: `name` (user-chosen, max 40, unique per user and work type ignoring case via `idx_gocrumbs_pages_name`), a fixed `work_type`, the same input columns as `gocrumbs_profiles`, `created_at`, `updated_at` |
| `gocrumbs_page_expenses` | A page's expense lines (like `gocrumbs_expenses`, keyed by `page_id`, deleted with the page) |
| `gocrumbs_page_extra_pay` | A page's extra pay lines (like `gocrumbs_extra_pay`, keyed by `page_id`, deleted with the page) |
| `migration_flags` | One row per one-time data migration that has run, so it never runs twice |
| `santa_events` | One Secret Santa year: `year` (unique), `budget` (€), `wishlist_url`, `status` (`draft`, `sent`, `recorded`), `created_by`, `sent_at`, and its email: `subject`, `message`, `rules`, `meme_url` (added with `ADD COLUMN IF NOT EXISTS`; their defaults, which years from before got, are the `santa.Default*` texts) |
| `santa_participants` | A year's participants: `name`, `email` (unique per year ignoring case), `receiver_id` (the draw; unique per year), `emailed_at`, `position`. Deleted with the year |
| `santa_address_checks` | Address checks by lowercase `email` (primary key), across years, times in UTC: `checked_at` (the notice went out), `bounced_at` and `bounce_reason` (a bounce that came after it), `scanned_at` (the inbox was last read for it) |
| `email_whitelist` | Approved registration emails |
| `email_blacklist` | Blocked registration emails |

---

## 🔄 Common Patterns

### Transaction Pattern
```go
tx, err := db.Begin()
if err != nil {
    return nil, err
}
defer tx.Rollback()  // Rollback if anything fails

// ... do operations with tx ...

if err := tx.Commit(); err != nil {
    return nil, err
}
```

### Null Handling Pattern
```go
var description sql.NullString
// ... scan into description ...
if description.Valid {
    group.Description = description.String
}
```

### Error Check Pattern
```go
if err == sql.ErrNoRows {
    return nil, ErrNotFound  // Our custom error
}
if err != nil {
    return nil, err  // Other database errors
}
```

---

## 🔧 stash.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateStashExpense` | `db *sql.DB, userID int, amount float64, description, category string` | `*models.StashExpense, error` | Adds a personal expense to the user's stash |
| `GetStashExpenses` | `db *sql.DB, userID int` | `[]models.StashExpense, error` | Returns all personal expenses for a user (newest first) |
| `UpdateStashExpense` | `db *sql.DB, expenseID, userID int, amount float64, description, category string` | `*models.StashExpense, error` | Updates a personal expense (only if owned by user) |
| `DeleteStashExpense` | `db *sql.DB, expenseID, userID int` | `error` | Removes a personal expense (only if owned by user) |
| `GetStashSummary` | `db *sql.DB, userID int` | `*models.StashSummary, error` | Total spent + breakdown by category |
| `ClearStashExpenses` | `db *sql.DB, userID int` | `error` | Removes all personal expenses for a user |

---

## 🔧 wish.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateWishItem` | `db *sql.DB, userID int, name, why, link string, cost *float64` | `*models.WishItem, error` | Adds an item to the user's wishlist |
| `GetWishItems` | `db *sql.DB, userID int` | `[]models.WishItem, error` | Returns all wishlist items for a user (newest first) |
| `UpdateWishItem` | `db *sql.DB, itemID, userID int, name, why, link string, cost *float64` | `*models.WishItem, error` | Updates a wishlist item (only if owned by user) |
| `DeleteWishItem` | `db *sql.DB, itemID, userID int` | `error` | Removes a wishlist item (only if owned by user) |

All personal functions only touch wishes with `list_id IS NULL`.

---

## 🔧 wish_lists.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `CreateWishList` | `db *sql.DB, userID int, name, description, emoji string, memberIDs []int` | `*models.WishList, error` | Creates a group with the creator as first member plus `memberIDs` (unknown IDs skipped) in one transaction; blank emoji defaults to 👥 |
| `GetUserWishLists` | `db *sql.DB, userID int` | `[]models.WishList, error` | Groups the user belongs to, newest first, with members, item count and total cost |
| `GetWishList` | `db *sql.DB, listID int` | `*models.WishList, error` | One group with members |
| `UpdateWishList` | `db *sql.DB, listID int, name, description, emoji string` | `error` | Edits a group's name, description and icon (blank emoji = 👥) |
| `IsWishListMember` | `db *sql.DB, listID, userID int` | `bool, error` | Membership check |
| `AddWishListMember` | `db *sql.DB, listID, userID int` | `error` | Adds a member; `ErrAlreadyMember` if already in |
| `RemoveWishListMember` | `db *sql.DB, listID, userID int` | `bool, error` | Removes a member and their wishes in the group; deletes the group when the last member leaves and returns `true` |
| `GetWishListItems` | `db *sql.DB, listID int` | `[]models.WishItem, error` | Wishes in a group with `AddedBy`, newest first |
| `CreateWishListItem` | `db *sql.DB, listID, userID int, name, why, link string, cost *float64` | `*models.WishItem, error` | Adds a wish to a group |
| `UpdateWishListItem` | `db *sql.DB, listID, itemID int, name, why, link string, cost *float64` | `*models.WishItem, error` | Edits a wish in a group |
| `DeleteWishListItem` | `db *sql.DB, listID, itemID int` | `error` | Deletes a wish from a group |

---

## 🔧 gocrumbs.go

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `GetGoCrumbsProfile` | `db *sql.DB, userID int` | `*models.GoCrumbsProfile, error` | The user's saved profile with its expense and extra pay lines (empty lists, never nil); `ErrNotFound` before the first save |
| `SaveGoCrumbsProfile` | `db *sql.DB, userID int, req *models.GoCrumbsRequest` | `*models.GoCrumbsProfile, error` | Creates or replaces the profile, its expense lines and its extra pay lines in one transaction and returns the saved profile |

`SaveGoCrumbsProfile` upserts the profile row first, which holds the row lock until commit, so two parallel saves by one user run one after the other and can't duplicate lines. `MaxGoCrumbsLines` (50) caps subscriptions plus custom lines and `MaxGoCrumbsExtraPayLines` (20) caps extra pay lines; the handler enforces both.

These single-profile functions and tables are deprecated: they only serve `/api/gocrumbs` until the frontend uses pages. Their data is copied once into pages and never written by the page code.

---

## 🔧 gocrumbs_pages.go

### Variables

| Name | Value | Description |
|------|-------|-------------|
| `MaxGoCrumbsPages` | `15` | Most pages per user and work type |
| `ErrGoCrumbsPageLimit` | `error` | The user already has 15 pages of that work type |
| `ErrGoCrumbsWorkTypeLocked` | `error` | A save would change the page's work type |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `ListGoCrumbsPages` | `db *sql.DB, userID int` | `[]models.GoCrumbsPageSummary, error` | The user's pages, both work types, oldest first (empty list, never nil) |
| `GetGoCrumbsPage` | `db *sql.DB, userID, pageID int` | `*models.GoCrumbsPage, error` | One page with its lines; `ErrNotFound` if it doesn't exist or belongs to someone else |
| `CreateGoCrumbsPage` | `db *sql.DB, userID int, req *models.GoCrumbsPageRequest` | `*models.GoCrumbsPage, error` | Creates a page and its lines; `ErrGoCrumbsPageLimit` at 15 of that work type, `ErrDuplicate` for a taken name |
| `UpdateGoCrumbsPage` | `db *sql.DB, userID, pageID int, req *models.GoCrumbsPageRequest` | `*models.GoCrumbsPage, error` | Replaces name, inputs and lines; `ErrNotFound`, `ErrDuplicate`, `ErrGoCrumbsWorkTypeLocked` |
| `DeleteGoCrumbsPage` | `db *sql.DB, userID, pageID int` | `error` | Deletes the page (its lines cascade); `ErrNotFound` |
| `copyGoCrumbsProfilesToPages` | `db *sql.DB` | `error` | Called by `RunMigrations`: copies every old profile with its lines into a page named "My budget", once |

- **Limit:** `CreateGoCrumbsPage` locks the user's row (`FOR NO KEY UPDATE`) before counting, so parallel creates are counted one after the other and can't pass 15.
- **Parallel saves:** `UpdateGoCrumbsPage` locks the page row first, so two saves of one page run one after the other and can't duplicate lines.
- **One-time copy:** the flag `gocrumbs_profiles_copied_to_pages` is inserted into `migration_flags` in the same transaction as the copy. A rerun, or a second machine booting at the same time (it waits on the flag's primary key), copies nothing, and deleting every page later doesn't bring "My budget" back. The old tables are only read.
- **Tests:** `gocrumbs_pages_test.go` runs against a real PostgreSQL given in `GOPHERDEBT_TEST_DATABASE_URL` (skipped without it). It wipes that database, so it refuses any database whose name doesn't end in `_test`.

---

## 🔧 santa.go

### Variables

| Name | Description |
|------|-------------|
| `SantaDraft`, `SantaSent`, `SantaRecorded` | Year statuses |
| `ErrSantaLocked` | The year is sent or recorded, so it can't be edited or drawn again |
| `ErrSantaChanged` | The participants changed while a draw was being saved |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `GetSantaEvents` | `db *sql.DB` | `[]models.SantaEvent, error` | Every year, newest first, with participants in the order entered |
| `GetSantaEvent` | `db *sql.DB, eventID int` | `*models.SantaEvent, error` | One year; `ErrNotFound` |
| `CreateSantaEvent` | `db *sql.DB, createdBy int, req *models.SantaEventRequest, status string` | `*models.SantaEvent, error` | A draft year, or with `SantaRecorded` a past draw whose pairs come from each `gives_to`. Email texts left out get the defaults. `ErrDuplicate` for a taken year or a repeated email |
| `UpdateSantaEvent` | `db *sql.DB, eventID int, req *models.SantaEventRequest` | `*models.SantaEvent, error` | Replaces a draft's details, email texts and participants; `ErrSantaLocked`, `ErrDuplicate`, `ErrNotFound` |
| `DeleteSantaEvent` | `db *sql.DB, eventID int` | `error` | Deletes the year and its participants; `ErrNotFound` |
| `GetSantaLastYearPairs` | `db *sql.DB, year int` | `[]SantaEmailPair, error` | Giver → receiver (lowercase emails) of the latest `sent` or `recorded` year before `year`; drafts don't count |
| `SaveSantaDraw` | `db *sql.DB, eventID int, receivers map[int]int` | `error` | Stores the draw (giver → receiver participant ID) and marks the year `sent`; `ErrSantaLocked`, `ErrSantaChanged` |
| `MarkSantaEmailed` | `db *sql.DB, participantID int` | `error` | Sets `emailed_at` |
| `SantaEmailKey` | `email string` | `string` | Trimmed lowercase email: how participants are matched across years and to accounts |
| `MarkSantaAddressChecked` | `db *sql.DB, email string, at time.Time` | `error` | The check notice went out at `at`; an earlier bounce or read is forgotten |
| `SantaBounceWindow` | `db *sql.DB, now time.Time` | `time.Time, bool, error` | When the oldest check still waiting for a read went out; `false` when none waits |
| `ApplySantaBounces` | `db *sql.DB, bounces []santa.Bounce, scanned_at time.Time` | `int, error` | Records each bounce that came after its check's notice, then marks every other check sent before `scanned_at` as read; returns how many bounced |

Participants come back with their address check (joined by email): `AddressStatus` is `unchecked` (none, or older than `santa.CheckValidFor`), `bounced`, `ok` (read `santa.CheckWait` or more after the notice, no bounce) or `pending`.

- **Locking:** `UpdateSantaEvent` and `SaveSantaDraw` lock the year's row (`FOR UPDATE`) and only go on while it's a draft, so a double click can't draw twice and an edit can't slip in during a draw.
- **Secrecy:** `models.SantaParticipant.ReceiverID` is `json:"-"`, so the draw never reaches a response. `santa_test.go` checks the JSON.

---

## 🔧 access_control.go

### Types

| Type | Purpose |
|------|---------|
| `WhitelistEntry` | Represents an approved email with metadata |
| `BlacklistEntry` | Represents a blocked email with reason |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `IsEmailWhitelisted` | `db *sql.DB, email string` | `bool, error` | Checks if email is in the whitelist |
| `IsEmailBlacklisted` | `db *sql.DB, email string` | `bool, error` | Checks if email is in the blacklist |
| `GetWhitelist` | `db *sql.DB` | `[]WhitelistEntry, error` | Returns all whitelisted emails |
| `GetBlacklist` | `db *sql.DB` | `[]BlacklistEntry, error` | Returns all blacklisted emails |
| `AddToWhitelist` | `db *sql.DB, email string, addedBy int` | `*WhitelistEntry, error` | Adds email to whitelist |
| `AddToBlacklist` | `db *sql.DB, email, reason string, addedBy int` | `*BlacklistEntry, error` | Adds email to blacklist |
| `RemoveFromWhitelist` | `db *sql.DB, id int` | `error` | Removes entry from whitelist |
| `RemoveFromBlacklist` | `db *sql.DB, id int` | `error` | Removes entry from blacklist |

---

## 🔧 security.go

Runs at the end of `RunMigrations` on every boot.

| Function | Description |
|----------|-------------|
| `lockDownPublicAPI` | Closes Supabase's auto-generated REST API (PostgREST, roles `anon` / `authenticated`) over the app tables: drops the old always-true RLS policies and revokes those roles' table and sequence grants. RLS stays enabled with **no policies**, so those roles see nothing even if a grant comes back. |
| `ensureUniqueEmailIgnoringCase` | Creates a unique index on `LOWER(email)` so case variants of an email can't both register. If such duplicates already exist, it logs a warning and skips the index instead of failing boot. |

**Why the app still has access:** the app's role owns the tables, and owners bypass RLS unless it is forced. (Every boot already runs `ALTER TABLE ... ENABLE ROW LEVEL SECURITY`, which only the owner can do.) `lockDownPublicAPI` checks this first: if the role doesn't own every app table, a table has `FORCE ROW LEVEL SECURITY`, and the role has no `BYPASSRLS`, it changes nothing and logs `WARNING: public API lockdown skipped ...`. Only existing policies and grants are touched, so after the first run it does no DDL.

**Do not add `USING (true)` policies.** A policy without a `TO` clause applies to every role, including `anon`, and would reopen the REST API.

---

## 🔧 retry.go

### Constants

| Constant | Value | Purpose |
|----------|-------|---------|
| `maxRetries` | `3` | Number of retry attempts for transient errors |

### Functions

| Function | Parameters | Returns | Description |
|----------|------------|---------|-------------|
| `retry[T]` | `label string, fn func() (T, error)` | `T, error` | Generic retry with backoff (150ms, 300ms). Skips retry for `ErrNotFound`/`ErrDuplicate` |

### How It Works
```
1. Execute fn()
2. If success → return result
3. If ErrNotFound or ErrDuplicate → return immediately (not transient)
4. If other error → log, wait 150ms × attempt, retry
5. After 3 failures → log and return last error
```
