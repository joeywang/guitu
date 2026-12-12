package api

import (
	"path/filepath"
	"testing"
	"time"
)

var failureClock = time.Date(2027, 1, 10, 12, 0, 0, 0, time.UTC)

func openFailureStore(t *testing.T) *Store {
	t.Helper()
	store, err := OpenStore(filepath.Join(t.TempDir(), "guitu.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { store.Close() })
	return store
}

// refuseWrites makes every statement of the given kind on table fail, as a full disk or a broken database would.
func refuseWrites(t *testing.T, store *Store, kind, table string) {
	t.Helper()
	if _, err := store.db.Exec(`CREATE TRIGGER refuse_` + kind + `_` + table + ` BEFORE ` + kind + ` ON ` + table +
		` BEGIN SELECT RAISE(ABORT, 'write refused'); END`); err != nil {
		t.Fatal(err)
	}
}

func userWithPendingPayment(t *testing.T, store *Store, ref string) User {
	t.Helper()
	user, _, err := store.FindOrCreateUser(email, failureClock)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.CreatePayment(user.ID, ref, Plan{ID: "month", PriceCents: 500, Days: 30}, failureClock); err != nil {
		t.Fatal(err)
	}
	return user
}

func paymentStatus(t *testing.T, store *Store, ref string) string {
	t.Helper()
	payment, _, err := store.PaymentByRef(ref)
	if err != nil {
		t.Fatal(err)
	}
	return payment.Status
}

func memberUntil(t *testing.T, store *Store) time.Time {
	t.Helper()
	user, _, err := store.FindOrCreateUser(email, failureClock)
	if err != nil {
		t.Fatal(err)
	}
	return user.MemberUntil
}

func TestSettlePaymentReportsNothingFoundWhenAWriteFails(t *testing.T) {
	for _, table := range []string{"payments", "users"} {
		t.Run(table, func(t *testing.T) {
			store := openFailureStore(t)
			userWithPendingPayment(t, store, "ref-1")
			before := memberUntil(t, store)
			refuseWrites(t, store, "UPDATE", table)

			found, err := store.SettlePayment("ref-1", failureClock)

			if err == nil || found {
				t.Fatalf("SettlePayment = found %v, err %v; want found false and an error", found, err)
			}
			if status := paymentStatus(t, store, "ref-1"); status != PaymentPending {
				t.Errorf("payment status = %q, want it left %q", status, PaymentPending)
			}
			if after := memberUntil(t, store); !after.Equal(before) {
				t.Errorf("membership moved from %v to %v on a failed settle", before, after)
			}
		})
	}
}

func TestBeginRefundReportsNothingFoundWhenTheWriteFails(t *testing.T) {
	store := openFailureStore(t)
	user := userWithPendingPayment(t, store, "ref-1")
	if _, err := store.SettlePayment("ref-1", failureClock); err != nil {
		t.Fatal(err)
	}
	refuseWrites(t, store, "UPDATE", "payments")

	begun, found, err := store.BeginRefund(user.ID, "ref-1", failureClock.Add(time.Hour))

	if err == nil || begun || found {
		t.Fatalf("BeginRefund = begun %v, found %v, err %v; want both false and an error", begun, found, err)
	}
	if status := paymentStatus(t, store, "ref-1"); status != PaymentPaid {
		t.Errorf("payment status = %q, want it left %q", status, PaymentPaid)
	}
}

func rememberedBatches(t *testing.T, store *Store) int {
	t.Helper()
	var count int
	if err := store.db.QueryRow(`SELECT COUNT(*) FROM usage_batches`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func TestAddUsageForgetsTheBatchWhenAUsageWriteFails(t *testing.T) {
	store := openFailureStore(t)
	refuseWrites(t, store, "INSERT", "usage_daily")

	if err := store.AddUsage("batch-1", map[int64]int64{1: 100}, failureClock); err == nil {
		t.Fatal("AddUsage succeeded with usage writes refused")
	}
	if count := rememberedBatches(t, store); count != 0 {
		t.Errorf("%d batches remembered after a failed report, want 0 so the node can send it again", count)
	}
}

func TestAddUsageRepeatedBatchKeepsBothIdentifiers(t *testing.T) {
	store := openFailureStore(t)
	if err := store.AddUsage("old", map[int64]int64{1: 100}, failureClock); err != nil {
		t.Fatal(err)
	}
	if err := store.AddUsage("repeat", map[int64]int64{1: 100}, failureClock.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	later := failureClock.Add(25 * time.Hour)

	if err := store.AddUsage("repeat", map[int64]int64{1: 100}, later); err != nil {
		t.Fatal(err)
	}

	if count := rememberedBatches(t, store); count != 2 {
		t.Errorf("%d batches remembered after a repeated report, want 2: neither identifier may expire", count)
	}
	used, err := store.UsageOn(1, day(failureClock))
	if err != nil {
		t.Fatal(err)
	}
	if used != 200 {
		t.Errorf("usage = %d, want 200: the repeat must not count", used)
	}
}
