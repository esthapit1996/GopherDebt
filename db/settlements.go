package db

import (
	"database/sql"
	"math"
	"sort"
	"time"

	"gopherdebt/models"
)

// debtShare is what one group member is owed (as a creditor) or owes (as a debtor)
type debtShare struct {
	userID int
	amount float64
}

// splitNetBalances splits net balances into creditors and debtors, each sorted by amount (largest
// first) and then by user ID. Map order is random, so without the sort the simplified "who pays whom"
// could change between two requests for the same group.
func splitNetBalances(net_balances map[int]float64) (creditors, debtors []debtShare) {
	for user_id, balance := range net_balances {
		if balance > 0.01 {
			creditors = append(creditors, debtShare{user_id, balance})
		} else if balance < -0.01 {
			debtors = append(debtors, debtShare{user_id, -balance})
		}
	}
	sortShares(creditors)
	sortShares(debtors)
	return creditors, debtors
}

func sortShares(shares []debtShare) {
	sort.Slice(shares, func(i, j int) bool {
		if shares[i].amount != shares[j].amount {
			return shares[i].amount > shares[j].amount
		}
		return shares[i].userID < shares[j].userID
	})
}

func CreateSettlement(db *sql.DB, groupID, paidBy, paidTo int, amount float64) (*models.Settlement, error) {
	var settlement models.Settlement
	err := db.QueryRow(
		`INSERT INTO settlements (group_id, paid_by, paid_to, amount) VALUES ($1, $2, $3, $4) RETURNING id, group_id, paid_by, paid_to, amount, created_at`,
		groupID, paidBy, paidTo, amount,
	).Scan(&settlement.ID, &settlement.GroupID, &settlement.PaidBy, &settlement.PaidTo, &settlement.Amount, &settlement.CreatedAt)
	if err != nil {
		return nil, err
	}
	return &settlement, nil
}

func GetGroupSettlements(d *sql.DB, groupID int) ([]models.Settlement, error) {
	return retry("GetGroupSettlements", func() ([]models.Settlement, error) {
		rows, err := d.Query(
			`SELECT id, group_id, paid_by, paid_to, amount, created_at FROM settlements WHERE group_id = $1 ORDER BY created_at DESC`,
			groupID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		settlements := []models.Settlement{} // never nil: an empty list is [] in the API, not null
		for rows.Next() {
			var settlement models.Settlement
			if err := rows.Scan(&settlement.ID, &settlement.GroupID, &settlement.PaidBy, &settlement.PaidTo, &settlement.Amount, &settlement.CreatedAt); err != nil {
				return nil, err
			}
			settlements = append(settlements, settlement)
		}
		return settlements, rows.Err()
	})
}

func DeleteSettlement(db *sql.DB, groupID, settlementID int) error {
	result, err := db.Exec(`DELETE FROM settlements WHERE id = $1 AND group_id = $2`, settlementID, groupID)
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

func CalculateGroupBalances(d *sql.DB, groupID int) ([]models.Balance, error) {
	return retry("CalculateGroupBalances", func() ([]models.Balance, error) {
		members, err := GetGroupMembers(d, groupID)
		if err != nil {
			return nil, err
		}

		userMap := make(map[int]*models.User)
		for i := range members {
			userMap[members[i].ID] = &members[i]
		}

		netBalances := make(map[int]float64)
		for _, member := range members {
			netBalances[member.ID] = 0
		}

		rows, err := d.Query(
			`SELECT e.paid_by, es.user_id, es.amount FROM expenses e INNER JOIN expense_splits es ON e.id = es.expense_id WHERE e.group_id = $1`,
			groupID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		for rows.Next() {
			var paidBy, owedBy int
			var amount float64
			if err := rows.Scan(&paidBy, &owedBy, &amount); err != nil {
				return nil, err
			}
			netBalances[paidBy] += amount
			netBalances[owedBy] -= amount
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}

		settlements, err := GetGroupSettlements(d, groupID)
		if err != nil {
			return nil, err
		}
		for _, s := range settlements {
			netBalances[s.PaidBy] += s.Amount
			netBalances[s.PaidTo] -= s.Amount
		}

		// Factor in expense payments (partial repayments)
		// When someone pays back their share of an expense, it's like a mini-settlement
		paymentRows, err := d.Query(
			`SELECT ep.paid_by, e.paid_by, ep.amount 
		FROM expense_payments ep 
		INNER JOIN expenses e ON ep.expense_id = e.id 
		WHERE e.group_id = $1`,
			groupID,
		)
		if err != nil {
			return nil, err
		}
		defer paymentRows.Close()

		for paymentRows.Next() {
			var paidBy, paidTo int
			var amount float64
			if err := paymentRows.Scan(&paidBy, &paidTo, &amount); err != nil {
				return nil, err
			}
			// The person who made the payment increases their balance (they've paid back)
			netBalances[paidBy] += amount
			// The original payer receives this payment
			netBalances[paidTo] -= amount
		}
		if err := paymentRows.Err(); err != nil {
			return nil, err
		}

		creditors, debtors := splitNetBalances(netBalances)

		balances := []models.Balance{} // never nil: an empty list is [] in the API, not null
		for len(creditors) > 0 && len(debtors) > 0 {
			creditor := &creditors[0]
			debtor := &debtors[0]

			amount := creditor.amount
			if debtor.amount < amount {
				amount = debtor.amount
			}

			if amount > 0.01 {
				balances = append(balances, models.Balance{
					FromUser: userMap[debtor.userID],
					ToUser:   userMap[creditor.userID],
					Amount:   amount,
				})
			}

			creditor.amount -= amount
			debtor.amount -= amount

			if creditor.amount < 0.01 {
				creditors = creditors[1:]
			}
			if debtor.amount < 0.01 {
				debtors = debtors[1:]
			}
		}

		return balances, nil
	})
}

func GetUserBalanceInGroup(d *sql.DB, groupID, userID int) (float64, error) {
	return retry("GetUserBalanceInGroup", func() (float64, error) {
		var paidTotal, owesTotal, settlementsPaid, settlementsReceived, paymentsMade, paymentsReceived float64
		err := d.QueryRow(
			`SELECT
				COALESCE((SELECT SUM(amount) FROM expenses WHERE group_id = $1 AND paid_by = $2), 0),
				COALESCE((SELECT SUM(es.amount) FROM expense_splits es INNER JOIN expenses e ON es.expense_id = e.id WHERE e.group_id = $1 AND es.user_id = $2), 0),
				COALESCE((SELECT SUM(amount) FROM settlements WHERE group_id = $1 AND paid_by = $2), 0),
				COALESCE((SELECT SUM(amount) FROM settlements WHERE group_id = $1 AND paid_to = $2), 0),
				COALESCE((SELECT SUM(ep.amount) FROM expense_payments ep INNER JOIN expenses e ON ep.expense_id = e.id WHERE e.group_id = $1 AND ep.paid_by = $2), 0),
				COALESCE((SELECT SUM(ep.amount) FROM expense_payments ep INNER JOIN expenses e ON ep.expense_id = e.id WHERE e.group_id = $1 AND e.paid_by = $2), 0)`,
			groupID, userID,
		).Scan(&paidTotal, &owesTotal, &settlementsPaid, &settlementsReceived, &paymentsMade, &paymentsReceived)
		if err != nil {
			return 0, err
		}

		balance := paidTotal - owesTotal + settlementsPaid - settlementsReceived + paymentsMade - paymentsReceived
		return balance, nil
	})
}

// IsGroupSettled returns true if all balances in the group are 0
func IsGroupSettled(db *sql.DB, groupID int) (bool, error) {
	balances, err := CalculateGroupBalances(db, groupID)
	if err != nil {
		return false, err
	}
	return len(balances) == 0, nil
}

// DebtOverviewItem represents a debt relationship with another user
type DebtOverviewItem struct {
	User   *models.User `json:"user"`
	Amount float64      `json:"amount"` // Positive = they owe you, Negative = you owe them
}

// groupDebt is one entry of a group's simplified "who pays whom" (CalculateGroupBalances) that
// involves the user
type groupDebt struct {
	group  models.Group
	other  *models.User
	amount float64 // Positive = they owe the user, negative = the user owes them
}

// userGroupDebts returns, for each of the user's groups, the entries of that group's balances that
// involve the user. The dashboard is built from these, so it always shows what the group pages show.
func userGroupDebts(d *sql.DB, userID int) ([]groupDebt, error) {
	groups, err := GetUserGroups(d, userID)
	if err != nil {
		return nil, err
	}
	debts := []groupDebt{}
	for _, group := range groups {
		balances, err := CalculateGroupBalances(d, group.ID)
		if err != nil {
			return nil, err
		}
		for _, b := range balances {
			if b.FromUser == nil || b.ToUser == nil {
				continue
			}
			if b.ToUser.ID == userID {
				debts = append(debts, groupDebt{group, b.FromUser, b.Amount})
			} else if b.FromUser.ID == userID {
				debts = append(debts, groupDebt{group, b.ToUser, -b.Amount})
			}
		}
	}
	return debts, nil
}

// cents rounds a sum of amounts to whole cents
func cents(amount float64) float64 {
	return math.Round(amount*100) / 100
}

// GetDebtOverview sums, per other user, what the user owes or is owed across all their groups. Each
// group counts with its simplified balances, so the dashboard and the group pages agree.
func GetDebtOverview(d *sql.DB, userID int) ([]DebtOverviewItem, error) {
	debts, err := userGroupDebts(d, userID)
	if err != nil {
		return nil, err
	}

	totals := map[int]*DebtOverviewItem{}
	for _, debt := range debts {
		item := totals[debt.other.ID]
		if item == nil {
			item = &DebtOverviewItem{User: debt.other}
			totals[debt.other.ID] = item
		}
		item.Amount += debt.amount
	}

	result := []DebtOverviewItem{} // never nil: an empty list is [] in the API, not null
	for _, item := range totals {
		item.Amount = cents(item.Amount)
		if math.Abs(item.Amount) >= 0.01 {
			result = append(result, *item)
		}
	}
	// Largest amount first, then by user, so the list has the same order on every request
	sort.Slice(result, func(i, j int) bool {
		a, b := math.Abs(result[i].Amount), math.Abs(result[j].Amount)
		if a != b {
			return a > b
		}
		return result[i].User.ID < result[j].User.ID
	})
	return result, nil
}

// DebtDetailItem is what the user owes or is owed by another user in one group
type DebtDetailItem struct {
	Type      string        `json:"type"` // always "group"
	GroupID   int           `json:"group_id"`
	GroupName string        `json:"group_name"`
	Amount    float64       `json:"amount"`   // Positive = they owe you, Negative = you owe them
	Expenses  []DebtExpense `json:"expenses"` // open expenses between the two users in this group, newest first
}

// DebtExpense is one expense between two users with a share still not paid back
type DebtExpense struct {
	ExpenseID   int       `json:"expense_id"`
	Description string    `json:"description"`
	Amount      float64   `json:"amount"` // what is left of the share. Positive = they owe you, Negative = you owe them
	CreatedAt   time.Time `json:"created_at"`
}

// GetDebtDetails splits the debt between the user and another user by group. The amounts are the
// groups' simplified balances, so they add up to the overview row and match each group page. Each group
// also lists the open expenses between the two. Those add up to the group amount unless the group's
// simplification routes debts through other members.
func GetDebtDetails(d *sql.DB, userID, otherUserID int) ([]DebtDetailItem, error) {
	debts, err := userGroupDebts(d, userID)
	if err != nil {
		return nil, err
	}

	items := []DebtDetailItem{} // never nil: an empty list is [] in the API, not null
	for _, debt := range debts {
		if debt.other.ID != otherUserID {
			continue
		}
		expenses, err := openExpensesBetween(d, debt.group.ID, userID, otherUserID)
		if err != nil {
			return nil, err
		}
		items = append(items, DebtDetailItem{
			Type:      "group",
			GroupID:   debt.group.ID,
			GroupName: debt.group.Name,
			Amount:    cents(debt.amount),
			Expenses:  expenses,
		})
	}
	return items, nil
}

// openExpensesBetween lists a group's expenses where one of the two users paid and the other has a
// share, with what is left of that share after their payments for it; fully paid ones are left out
func openExpensesBetween(d *sql.DB, groupID, userID, otherUserID int) ([]DebtExpense, error) {
	return retry("openExpensesBetween", func() ([]DebtExpense, error) {
		rows, err := d.Query(
			`SELECT e.id, e.description, e.created_at, e.paid_by,
			        es.amount - COALESCE((SELECT SUM(ep.amount) FROM expense_payments ep
			                              WHERE ep.expense_id = e.id AND ep.paid_by = es.user_id), 0)
			 FROM expenses e
			 INNER JOIN expense_splits es ON e.id = es.expense_id
			 WHERE e.group_id = $1
			   AND ((e.paid_by = $2 AND es.user_id = $3) OR (e.paid_by = $3 AND es.user_id = $2))
			 ORDER BY e.created_at DESC, e.id DESC`,
			groupID, userID, otherUserID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		expenses := []DebtExpense{} // never nil: an empty list is [] in the API, not null
		for rows.Next() {
			var e DebtExpense
			var paid_by int
			var remaining float64
			if err := rows.Scan(&e.ExpenseID, &e.Description, &e.CreatedAt, &paid_by, &remaining); err != nil {
				return nil, err
			}
			if remaining <= 0.01 {
				continue
			}
			e.Amount = cents(remaining)
			if paid_by != userID {
				e.Amount = -e.Amount
			}
			expenses = append(expenses, e)
		}
		return expenses, rows.Err()
	})
}

// PaymentHistoryItem represents a payment in the user's history
type PaymentHistoryItem struct {
	ID          int          `json:"id"`
	Type        string       `json:"type"` // "settlement" or "expense_payment"
	OtherUser   *models.User `json:"other_user"`
	Amount      float64      `json:"amount"`
	IsPayer     bool         `json:"is_payer"` // true if current user paid, false if received
	GroupName   string       `json:"group_name"`
	Description string       `json:"description,omitempty"`
	CreatedAt   string       `json:"created_at"`
}

// GetPaymentHistory returns the user's settlements and expense payments made after their last clear
func GetPaymentHistory(d *sql.DB, userID int) ([]PaymentHistoryItem, error) {
	return retry("GetPaymentHistory", func() ([]PaymentHistoryItem, error) {
		history := []PaymentHistoryItem{} // never nil: an empty list is [] in the API, not null

		// Get settlements where user is payer or receiver
		rows, err := d.Query(
			`SELECT s.id, s.paid_by, s.paid_to, s.amount, s.created_at, g.name as group_name,
				u_payer.id, u_payer.email, u_payer.name, u_payer.created_at,
				u_receiver.id, u_receiver.email, u_receiver.name, u_receiver.created_at
			FROM settlements s
			JOIN groups g ON s.group_id = g.id
			JOIN users u_payer ON s.paid_by = u_payer.id
			JOIN users u_receiver ON s.paid_to = u_receiver.id
			WHERE (s.paid_by = $1 OR s.paid_to = $1)
			  AND s.created_at > COALESCE((SELECT history_cleared_at FROM users WHERE id = $1), '-infinity')
			ORDER BY s.created_at DESC`,
			userID,
		)
		if err != nil {
			return nil, err
		}
		defer rows.Close()

		for rows.Next() {
			var id, payerID, receiverID int
			var amount float64
			var createdAt, groupName string
			var payer, receiver models.User

			if err := rows.Scan(
				&id, &payerID, &receiverID, &amount, &createdAt, &groupName,
				&payer.ID, &payer.Email, &payer.Name, &payer.CreatedAt,
				&receiver.ID, &receiver.Email, &receiver.Name, &receiver.CreatedAt,
			); err != nil {
				continue
			}

			isPayer := payerID == userID
			var otherUser *models.User
			if isPayer {
				otherUser = &receiver
			} else {
				otherUser = &payer
			}

			history = append(history, PaymentHistoryItem{
				ID:          id,
				Type:        "settlement",
				OtherUser:   otherUser,
				Amount:      amount,
				IsPayer:     isPayer,
				GroupName:   groupName,
				Description: "Settlement",
				CreatedAt:   createdAt,
			})
		}

		// Get expense payments where user is payer or the expense owner
		paymentRows, err := d.Query(
			`SELECT ep.id, ep.paid_by, e.paid_by as expense_owner, ep.amount, ep.created_at, g.name as group_name, e.description,
				u_payer.id, u_payer.email, u_payer.name, u_payer.created_at,
				u_owner.id, u_owner.email, u_owner.name, u_owner.created_at
			FROM expense_payments ep
			JOIN expenses e ON ep.expense_id = e.id
			JOIN groups g ON e.group_id = g.id
			JOIN users u_payer ON ep.paid_by = u_payer.id
			JOIN users u_owner ON e.paid_by = u_owner.id
			WHERE (ep.paid_by = $1 OR e.paid_by = $1)
			  AND ep.created_at > COALESCE((SELECT history_cleared_at FROM users WHERE id = $1), '-infinity')
			ORDER BY ep.created_at DESC`,
			userID,
		)
		if err != nil {
			return nil, err
		}
		defer paymentRows.Close()

		for paymentRows.Next() {
			var id, payerID, ownerID int
			var amount float64
			var createdAt, groupName, description string
			var payer, owner models.User

			if err := paymentRows.Scan(
				&id, &payerID, &ownerID, &amount, &createdAt, &groupName, &description,
				&payer.ID, &payer.Email, &payer.Name, &payer.CreatedAt,
				&owner.ID, &owner.Email, &owner.Name, &owner.CreatedAt,
			); err != nil {
				continue
			}

			isPayer := payerID == userID
			var otherUser *models.User
			if isPayer {
				otherUser = &owner
			} else {
				otherUser = &payer
			}

			history = append(history, PaymentHistoryItem{
				ID:          id,
				Type:        "expense_payment",
				OtherUser:   otherUser,
				Amount:      amount,
				IsPayer:     isPayer,
				GroupName:   groupName,
				Description: description,
				CreatedAt:   createdAt,
			})
		}

		// Sort by created_at descending (most recent first)
		for i := 0; i < len(history)-1; i++ {
			for j := 0; j < len(history)-i-1; j++ {
				if history[j].CreatedAt < history[j+1].CreatedAt {
					history[j], history[j+1] = history[j+1], history[j]
				}
			}
		}

		if len(history) > 250 {
			history = history[:250]
		}

		return history, nil
	})
}

// ClearPaymentHistory hides the user's payment history up to now, for that user only.
// Settlements and expense payments are never deleted: balances are computed from them,
// and the other party still sees them in their own history.
func ClearPaymentHistory(db *sql.DB, userID int) error {
	result, err := db.Exec(`UPDATE users SET history_cleared_at = CURRENT_TIMESTAMP WHERE id = $1`, userID)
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
