package modelprovider

import (
	"context"
	"testing"
)

type testLedger struct {
	reserved, released int64
	day                string
}

func (l *testLedger) ReserveModelTokens(_ context.Context, _, day string, amount, limit int64) error {
	l.reserved += amount
	l.day = day
	return nil
}
func (l *testLedger) ReleaseModelTokens(_ context.Context, _, day string, amount int64) error {
	if day != l.day {
		panic("reservation day changed")
	}
	l.released += amount
	return nil
}
func TestBudgetFailsClosedAndSettlesKnownUsage(t *testing.T) {
	c := testConfig()
	c.Profiles[0].DailyTokenBudget = 100000
	service, err := New(c)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.reserve(context.Background(), service.profiles["review"], 100, 0); err != ErrBudgetExceeded {
		t.Fatal("budget without ledger did not fail closed")
	}
	ledger := &testLedger{}
	service.ledger = ledger
	settle, err := service.reserve(context.Background(), service.profiles["review"], 100, 0)
	if err != nil {
		t.Fatal(err)
	}
	settle(0, 0)
	if ledger.released != 0 {
		t.Fatal("ambiguous usage released budget")
	}
	settle(10, 2)
	if ledger.reserved-ledger.released != 12 {
		t.Fatal("known usage not settled")
	}
}
