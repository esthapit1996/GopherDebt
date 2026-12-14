package db

import (
	"reflect"
	"testing"
)

// The same balances must always give the same creditor and debtor order, whatever order the map
// iterates in, so the group's "who pays whom" doesn't change between requests
func TestSplitNetBalancesIsStable(t *testing.T) {
	net_balances := map[int]float64{1: 10, 2: 5, 3: -10, 4: -5, 5: 5, 6: 0.005, 7: -0.005}
	want_creditors := []debtShare{{1, 10}, {2, 5}, {5, 5}}
	want_debtors := []debtShare{{3, 10}, {4, 5}}

	for i := 0; i < 50; i++ {
		creditors, debtors := splitNetBalances(net_balances)
		if !reflect.DeepEqual(creditors, want_creditors) {
			t.Fatalf("creditors = %v, want %v", creditors, want_creditors)
		}
		if !reflect.DeepEqual(debtors, want_debtors) {
			t.Fatalf("debtors = %v, want %v", debtors, want_debtors)
		}
	}
}
