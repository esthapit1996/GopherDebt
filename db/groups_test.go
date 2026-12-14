package db

import (
	"database/sql"
	"reflect"
	"testing"
)

func groupIDs(t *testing.T, d *sql.DB, user_id int) []int {
	t.Helper()
	groups, err := GetUserGroups(d, user_id)
	if err != nil {
		t.Fatal(err)
	}
	ids := []int{}
	for _, g := range groups {
		ids = append(ids, g.ID)
	}
	return ids
}

func testGroup(t *testing.T, d *sql.DB, name string, created_by int, members ...int) int {
	t.Helper()
	g, err := CreateGroup(d, name, "", "", created_by)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if err := AddGroupMember(d, g.ID, m); err != nil {
			t.Fatal(err)
		}
	}
	return g.ID
}

// Each member orders their own groups; new groups show first; foreign and missing IDs are harmless
func TestSetGroupOrder(t *testing.T) {
	d := testDB(t)
	a, b := testUser(t, d, 1), testUser(t, d, 2)
	g1 := testGroup(t, d, "one", a, b)
	g2 := testGroup(t, d, "two", a, b)
	g3 := testGroup(t, d, "three", a)
	only_b := testGroup(t, d, "b only", b)

	if got, want := groupIDs(t, d, a), []int{g3, g2, g1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("default order: got %v, want newest first %v", got, want)
	}

	if err := SetGroupOrder(d, a, []int{g1, g3, g2, only_b}); err != nil {
		t.Fatal(err)
	}
	if got, want := groupIDs(t, d, a), []int{g1, g3, g2}; !reflect.DeepEqual(got, want) {
		t.Errorf("after reorder: got %v, want %v", got, want)
	}
	if got, want := groupIDs(t, d, b), []int{only_b, g2, g1}; !reflect.DeepEqual(got, want) {
		t.Errorf("other member's order changed: got %v, want %v", got, want)
	}

	g4 := testGroup(t, d, "four", a)
	if got, want := groupIDs(t, d, a), []int{g4, g1, g3, g2}; !reflect.DeepEqual(got, want) {
		t.Errorf("new group: got %v, want it first %v", got, want)
	}

	// a partial list sets only the listed groups; ties fall back to newest first (g2 before g1)
	if err := SetGroupOrder(d, a, []int{g2}); err != nil {
		t.Fatal(err)
	}
	if got, want := groupIDs(t, d, a), []int{g4, g2, g1, g3}; !reflect.DeepEqual(got, want) {
		t.Errorf("partial reorder: got %v, want %v", got, want)
	}
}
