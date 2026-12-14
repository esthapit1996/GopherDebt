package db

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"gopherdebt/models"
	"gopherdebt/santa"
)

// Secret Santa year statuses
const (
	SantaDraft    = "draft"    // participants can still change; nothing drawn
	SantaSent     = "sent"     // drawn and emailed; locked
	SantaRecorded = "recorded" // a past draw typed in, so the next draw avoids its pairs
)

var (
	// ErrSantaLocked: the year is already drawn (or recorded), so it can't be edited or drawn again
	ErrSantaLocked = errors.New("secret santa year is locked")
	// ErrSantaChanged: the participants changed while a draw was being saved
	ErrSantaChanged = errors.New("secret santa participants changed")
)

func scanSantaEvent(row scanner, e *models.SantaEvent) error {
	return row.Scan(&e.ID, &e.Year, &e.Budget, &e.WishlistURL, &e.Status, &e.CreatedAt, &e.SentAt,
		&e.Subject, &e.Message, &e.Rules, &e.MemeURL)
}

const santaEventSelect = `SELECT id, year, budget, wishlist_url, status, created_at, sent_at,
	subject, message, rules, meme_url FROM santa_events`

// santaContent is the request's email texts, with the defaults for any left out
func santaContent(req *models.SantaEventRequest) (subject, message, rules, meme_url string) {
	or := func(given *string, fallback string) string {
		if given == nil {
			return fallback
		}
		return *given
	}
	return or(req.Subject, santa.DefaultSubject), or(req.Message, santa.DefaultMessage),
		or(req.Rules, santa.DefaultRules), or(req.MemeURL, santa.DefaultMemeURL)
}

// Address check statuses (models.SantaParticipant.AddressStatus)
const (
	SantaAddressUnchecked = "unchecked"
	SantaAddressPending   = "pending"
	SantaAddressOK        = "ok"
	SantaAddressBounced   = "bounced"
)

// santaAddressStatus: a check older than santa.CheckValidFor counts as none, and an address only
// counts as working once the inbox was read santa.CheckWait or more after its notice
func santaAddressStatus(checked, bounced, scanned *time.Time, now time.Time) string {
	switch {
	case checked == nil || checked.Before(now.Add(-santa.CheckValidFor)):
		return SantaAddressUnchecked
	case bounced != nil:
		return SantaAddressBounced
	case scanned != nil && !scanned.Before(checked.Add(santa.CheckWait)):
		return SantaAddressOK
	}
	return SantaAddressPending
}

// santaParticipants loads participants grouped by event, in the order they were entered, with
// their address check. where filters on p (santa_participants).
func santaParticipants(d *sql.DB, where string, args ...any) (map[int][]models.SantaParticipant, error) {
	rows, err := d.Query(
		`SELECT p.event_id, p.id, p.name, p.email, p.receiver_id, p.emailed_at,
			a.checked_at, a.bounced_at, a.scanned_at, COALESCE(a.bounce_reason, '')
		 FROM santa_participants p LEFT JOIN santa_address_checks a ON a.email = lower(p.email) `+where+`
		 ORDER BY p.position, p.id`,
		args...,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	participants := map[int][]models.SantaParticipant{}
	now := time.Now()
	for rows.Next() {
		var event_id int
		var p models.SantaParticipant
		var bounced_at, scanned_at *time.Time
		if err := rows.Scan(&event_id, &p.ID, &p.Name, &p.Email, &p.ReceiverID, &p.EmailedAt,
			&p.AddressCheckedAt, &bounced_at, &scanned_at, &p.AddressBounce); err != nil {
			return nil, err
		}
		p.AddressStatus = santaAddressStatus(p.AddressCheckedAt, bounced_at, scanned_at, now)
		if p.AddressStatus != SantaAddressBounced {
			p.AddressBounce = ""
		}
		participants[event_id] = append(participants[event_id], p)
	}
	return participants, rows.Err()
}

// GetSantaEvents returns every Secret Santa year, newest first, with participants
func GetSantaEvents(d *sql.DB) ([]models.SantaEvent, error) {
	return retry("GetSantaEvents", func() ([]models.SantaEvent, error) {
		rows, err := d.Query(santaEventSelect + ` ORDER BY year DESC`)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		events := []models.SantaEvent{}
		for rows.Next() {
			var e models.SantaEvent
			if err := scanSantaEvent(rows, &e); err != nil {
				return nil, err
			}
			events = append(events, e)
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
		participants, err := santaParticipants(d, "")
		if err != nil {
			return nil, err
		}
		for i := range events {
			events[i].Participants = participants[events[i].ID]
			if events[i].Participants == nil {
				events[i].Participants = []models.SantaParticipant{}
			}
		}
		return events, nil
	})
}

// GetSantaEvent returns one Secret Santa year with participants
func GetSantaEvent(d *sql.DB, eventID int) (*models.SantaEvent, error) {
	return retry("GetSantaEvent", func() (*models.SantaEvent, error) {
		var e models.SantaEvent
		err := scanSantaEvent(d.QueryRow(santaEventSelect+` WHERE id = $1`, eventID), &e)
		if err == sql.ErrNoRows {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		participants, err := santaParticipants(d, `WHERE p.event_id = $1`, eventID)
		if err != nil {
			return nil, err
		}
		e.Participants = participants[eventID]
		if e.Participants == nil {
			e.Participants = []models.SantaParticipant{}
		}
		return &e, nil
	})
}

// insertSantaParticipants adds the participants in order. With link set (a recorded past draw),
// each one's receiver is then looked up by their gives_to email.
func insertSantaParticipants(tx *sql.Tx, eventID int, participants []models.SantaParticipantRequest, link bool) error {
	for i, p := range participants {
		if _, err := tx.Exec(
			`INSERT INTO santa_participants (event_id, name, email, position) VALUES ($1, $2, $3, $4)`,
			eventID, p.Name, p.Email, i,
		); err != nil {
			return duplicateName(err)
		}
	}
	if !link {
		return nil
	}
	for _, p := range participants {
		result, err := tx.Exec(
			`UPDATE santa_participants g SET receiver_id = r.id
			 FROM santa_participants r
			 WHERE g.event_id = $1 AND r.event_id = $1 AND lower(g.email) = lower($2) AND lower(r.email) = lower($3)`,
			eventID, p.Email, p.GivesTo,
		)
		if err != nil {
			return duplicateName(err)
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return errors.New("recorded pair " + p.Email + " → " + p.GivesTo + " not found")
		}
	}
	return nil
}

// CreateSantaEvent creates a draft year, or with status SantaRecorded a past draw with its pairs.
// Email texts left out get the defaults.
// A year that already exists gives ErrDuplicate, as do two participants with one email.
func CreateSantaEvent(d *sql.DB, createdBy int, req *models.SantaEventRequest, status string) (*models.SantaEvent, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	subject, message, rules, meme_url := santaContent(req)
	var event_id int
	if err := tx.QueryRow(
		`INSERT INTO santa_events (year, budget, wishlist_url, status, created_by, subject, message, rules, meme_url)
		 VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) RETURNING id`,
		req.Year, req.Budget, req.WishlistURL, status, createdBy, subject, message, rules, meme_url,
	).Scan(&event_id); err != nil {
		return nil, duplicateName(err)
	}
	if err := insertSantaParticipants(tx, event_id, req.Participants, status == SantaRecorded); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return GetSantaEvent(d, event_id)
}

// lockSantaDraft locks a year's row for the transaction; anything but a draft gives ErrSantaLocked
func lockSantaDraft(tx *sql.Tx, eventID int) error {
	var status string
	err := tx.QueryRow(`SELECT status FROM santa_events WHERE id = $1 FOR UPDATE`, eventID).Scan(&status)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != SantaDraft {
		return ErrSantaLocked
	}
	return nil
}

// UpdateSantaEvent replaces a draft year's details, email texts and participants
func UpdateSantaEvent(d *sql.DB, eventID int, req *models.SantaEventRequest) (*models.SantaEvent, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := lockSantaDraft(tx, eventID); err != nil {
		return nil, err
	}
	subject, message, rules, meme_url := santaContent(req)
	if _, err := tx.Exec(
		`UPDATE santa_events SET year = $1, budget = $2, wishlist_url = $3,
		 subject = $4, message = $5, rules = $6, meme_url = $7 WHERE id = $8`,
		req.Year, req.Budget, req.WishlistURL, subject, message, rules, meme_url, eventID,
	); err != nil {
		return nil, duplicateName(err)
	}
	if _, err := tx.Exec(`DELETE FROM santa_participants WHERE event_id = $1`, eventID); err != nil {
		return nil, err
	}
	if err := insertSantaParticipants(tx, eventID, req.Participants, false); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return GetSantaEvent(d, eventID)
}

// DeleteSantaEvent removes a year and its participants
func DeleteSantaEvent(d *sql.DB, eventID int) error {
	result, err := d.Exec(`DELETE FROM santa_events WHERE id = $1`, eventID)
	if err != nil {
		return err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

// SantaEmailPair is one giver → receiver link of a past year, by lowercase email
type SantaEmailPair struct {
	Giver, Receiver string
}

// GetSantaLastYearPairs returns the pairs of the latest drawn or recorded year before year, so the
// next draw gives everyone someone new. Empty when there's no such year.
func GetSantaLastYearPairs(d *sql.DB, year int) ([]SantaEmailPair, error) {
	return retry("GetSantaLastYearPairs", func() ([]SantaEmailPair, error) {
		rows, err := d.Query(
			`SELECT lower(g.email), lower(r.email)
			 FROM santa_participants g JOIN santa_participants r ON r.id = g.receiver_id
			 WHERE g.event_id = (
				SELECT id FROM santa_events WHERE year < $1 AND status IN ('sent', 'recorded')
				ORDER BY year DESC LIMIT 1)`,
			year,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		pairs := []SantaEmailPair{}
		for rows.Next() {
			var p SantaEmailPair
			if err := rows.Scan(&p.Giver, &p.Receiver); err != nil {
				return nil, err
			}
			pairs = append(pairs, p)
		}
		return pairs, rows.Err()
	})
}

// SaveSantaDraw stores a draft year's draw (giver participant ID → receiver participant ID) and
// locks the year as sent. Gives ErrSantaLocked when it was already drawn, and ErrSantaChanged
// when the participants no longer match the draw.
func SaveSantaDraw(d *sql.DB, eventID int, receivers map[int]int) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := lockSantaDraft(tx, eventID); err != nil {
		return err
	}
	var count int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM santa_participants WHERE event_id = $1`, eventID).Scan(&count); err != nil {
		return err
	}
	if count != len(receivers) {
		return ErrSantaChanged
	}
	for giver, receiver := range receivers {
		result, err := tx.Exec(
			`UPDATE santa_participants SET receiver_id = $1
			 WHERE id = $2 AND event_id = $3 AND EXISTS (SELECT 1 FROM santa_participants WHERE id = $1 AND event_id = $3)`,
			receiver, giver, eventID,
		)
		if err != nil {
			return err
		}
		if rows, err := result.RowsAffected(); err != nil || rows != 1 {
			return ErrSantaChanged
		}
	}
	if _, err := tx.Exec(
		`UPDATE santa_events SET status = 'sent', sent_at = CURRENT_TIMESTAMP WHERE id = $1`,
		eventID,
	); err != nil {
		return err
	}
	return tx.Commit()
}

// MarkSantaEmailed records that a participant's email went out
func MarkSantaEmailed(d *sql.DB, participantID int) error {
	_, err := d.Exec(`UPDATE santa_participants SET emailed_at = CURRENT_TIMESTAMP WHERE id = $1`, participantID)
	return err
}

// SantaEmailKey is how participants are matched across years and to accounts
func SantaEmailKey(email string) string {
	return strings.ToLower(strings.TrimSpace(email))
}

// MarkSantaAddressChecked records that the check notice went out to email at at; a bounce or read
// from an earlier check is forgotten
func MarkSantaAddressChecked(d *sql.DB, email string, at time.Time) error {
	_, err := d.Exec(
		`INSERT INTO santa_address_checks (email, checked_at) VALUES ($1, $2)
		 ON CONFLICT (email) DO UPDATE SET checked_at = EXCLUDED.checked_at, bounced_at = NULL, bounce_reason = '', scanned_at = NULL`,
		SantaEmailKey(email), at.UTC(),
	)
	return err
}

// SantaBounceWindow returns when the oldest check still waiting for the inbox to be read went out;
// ok is false when no check is waiting
func SantaBounceWindow(d *sql.DB, now time.Time) (since time.Time, ok bool, err error) {
	var oldest sql.NullTime
	err = d.QueryRow(
		`SELECT MIN(checked_at) FROM santa_address_checks
		 WHERE bounced_at IS NULL AND checked_at > $1
		   AND (scanned_at IS NULL OR scanned_at < checked_at + $2 * interval '1 second')`,
		now.Add(-santa.CheckValidFor).UTC(), int(santa.CheckWait/time.Second),
	).Scan(&oldest)
	if err != nil || !oldest.Valid {
		return time.Time{}, false, err
	}
	return oldest.Time, true, nil
}

// ApplySantaBounces records the bounces that answer a check (they came after its notice), then marks
// every other check sent before scanned_at as read. scanned_at is when the inbox read started, so a
// bounce that arrived during the read isn't missed. Returns how many addresses bounced.
func ApplySantaBounces(d *sql.DB, bounces []santa.Bounce, scanned_at time.Time) (int, error) {
	tx, err := d.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	bounced := 0
	for _, b := range bounces {
		result, err := tx.Exec(
			`UPDATE santa_address_checks SET bounced_at = $2, bounce_reason = $3
			 WHERE email = $1 AND bounced_at IS NULL AND checked_at <= $2`,
			SantaEmailKey(b.Email), b.At.UTC(), b.Reason,
		)
		if err != nil {
			return 0, err
		}
		if rows, err := result.RowsAffected(); err == nil {
			bounced += int(rows)
		}
	}
	if _, err := tx.Exec(
		`UPDATE santa_address_checks SET scanned_at = $1 WHERE bounced_at IS NULL AND checked_at <= $1`,
		scanned_at.UTC(),
	); err != nil {
		return 0, err
	}
	return bounced, tx.Commit()
}
