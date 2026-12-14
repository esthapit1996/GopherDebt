package db

import (
	"testing"

	"gopherdebt/models"
)

// The dashboard must show what the group page shows. A pays 20 for A and B, then B pays 20 for B and
// C: the group says "C owes A 10", so B's dashboard is settled and A's shows only C.
func TestDebtOverviewFollowsGroupBalances(t *testing.T) {
	d := testDB(t)
	a, b, c := testUser(t, d, 1), testUser(t, d, 2), testUser(t, d, 3)
	group, err := CreateGroup(d, "Trip", "", "", a)
	if err != nil {
		t.Fatal(err)
	}
	for _, user_id := range []int{b, c} {
		if err := AddGroupMember(d, group.ID, user_id); err != nil {
			t.Fatal(err)
		}
	}
	expense := func(paid_by, other int) {
		t.Helper()
		splits := []models.ExpenseSplitInput{{UserID: paid_by, Amount: 10}, {UserID: other, Amount: 10}}
		if _, err := CreateExpense(d, group.ID, paid_by, 20, "Dinner", "equal", splits); err != nil {
			t.Fatal(err)
		}
	}
	expense(a, b)
	expense(b, c)

	overview := func(user_id int) map[int]float64 {
		t.Helper()
		items, err := GetDebtOverview(d, user_id)
		if err != nil {
			t.Fatal(err)
		}
		got := map[int]float64{}
		for _, item := range items {
			got[item.User.ID] = item.Amount
		}
		return got
	}
	if got := overview(a); len(got) != 1 || got[c] != 10 {
		t.Errorf("A's overview = %v, want only C owing 10", got)
	}
	if got := overview(b); len(got) != 0 {
		t.Errorf("B's overview = %v, want settled", got)
	}
	if got := overview(c); len(got) != 1 || got[a] != -10 {
		t.Errorf("C's overview = %v, want only owing A 10", got)
	}

	details, err := GetDebtDetails(d, a, c)
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 1 || details[0].GroupID != group.ID || details[0].Amount != 10 {
		t.Errorf("A's details with C = %+v, want one item of 10 in the group", details)
	}

	// C pays A as the group suggests: everyone is settled, on the dashboard too
	if _, err := CreateSettlement(d, group.ID, c, a, 10); err != nil {
		t.Fatal(err)
	}
	for _, user_id := range []int{a, b, c} {
		if got := overview(user_id); len(got) != 0 {
			t.Errorf("overview of user %d after settling = %v, want settled", user_id, got)
		}
	}
}

// Each group in the breakdown lists the open expenses between the two users, newest first, with what
// is left of each share after payments; fully paid expenses are left out
func TestDebtDetailsListOpenExpenses(t *testing.T) {
	d := testDB(t)
	a, b := testUser(t, d, 1), testUser(t, d, 2)
	group, err := CreateGroup(d, "Flat", "", "", a)
	if err != nil {
		t.Fatal(err)
	}
	if err := AddGroupMember(d, group.ID, b); err != nil {
		t.Fatal(err)
	}
	expense := func(paid_by, other int, description string) int {
		t.Helper()
		splits := []models.ExpenseSplitInput{{UserID: paid_by, Amount: 10}, {UserID: other, Amount: 10}}
		e, err := CreateExpense(d, group.ID, paid_by, 20, description, "equal", splits)
		if err != nil {
			t.Fatal(err)
		}
		return e.ID
	}
	rent := expense(a, b, "Rent")
	paid := expense(a, b, "Paid back")
	food := expense(b, a, "Food")
	if _, err := CreateExpensePayment(d, rent, b, 4, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := CreateExpensePayment(d, paid, b, 10, ""); err != nil {
		t.Fatal(err)
	}

	details, err := GetDebtDetails(d, a, b)
	if err != nil {
		t.Fatal(err)
	}
	if len(details) != 1 || details[0].Amount != -4 {
		t.Fatalf("details = %+v, want one group where A owes B 4", details)
	}
	got := details[0].Expenses
	if len(got) != 2 || got[0].ExpenseID != food || got[0].Amount != -10 || got[1].ExpenseID != rent || got[1].Amount != 6 {
		t.Errorf("expenses = %+v, want Food -10 then Rent +6", got)
	}
}
