package ledger_test

import (
	"testing"
	"time"

	"github.com/cwnelson/fangorn/internal/ledger"
	"github.com/cwnelson/fangorn/internal/models"
)

// A linked goal counts money added to its account from the day it starts —
// transfers and income deposited there — but not the balance already there,
// not interest the account earned, and not money moved in before it began.
// Money taken back out comes from that free money first.
func TestGoalCountsMoneyMovedIn(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 5000)
	savings := f.account("Savings", models.AccountSavings, 2000)
	gifts := f.category("Gifts", models.KindIncome)
	today := ledger.Household{Timezone: "America/Denver"}.Today()
	day := today.Format(models.DateOnly)
	yesterday := today.AddDate(0, 0, -1).Format(models.DateOnly)

	f.transfer(checking.ID, savings.ID, 999, yesterday) // before the goal

	monthly := 200.0
	goal, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Emergency fund", TargetAmount: 1000, AccountID: &savings.ID, MonthlyAmount: &monthly,
	})
	if err != nil {
		t.Fatal(err)
	}
	if goal.StartedOn != day {
		t.Errorf("started_on = %s, want today %s", goal.StartedOn, day)
	}
	money(t, "nothing moved yet", goal.Saved, 0)

	f.transfer(checking.ID, savings.ID, 300, day)
	f.transfer(savings.ID, checking.ID, 50, day)
	f.txn(savings.ID, models.KindIncome, day, 25, &gifts.ID) // deposited straight in: counts
	interest := f.txn(savings.ID, models.KindIncome, day, 7.5, &gifts.ID)
	if _, err := f.svc.DB().Exec(`UPDATE transactions SET source = 'interest' WHERE id = $1`, interest.ID); err != nil {
		t.Fatal(err)
	}

	goal, err = f.svc.GetGoal(f.ctx, f.hh, goal.ID)
	if err != nil {
		t.Fatal(err)
	}
	// $2,999 was there before it and $7.50 of interest is free: the $50
	// withdrawal comes out of that, not the goal.
	money(t, "moved in plus income deposited", goal.Saved, 325)

	bm, err := f.svc.BudgetMonth(f.ctx, f.hh, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bm.Savings) != 1 {
		t.Fatalf("got %d savings lines, want 1", len(bm.Savings))
	}
	line := bm.Savings[0]
	money(t, "planned", line.Monthly, 200)
	money(t, "moved this month", line.Moved, 325)
	money(t, "saved overall", line.Saved, 325)

	// A goal without a monthly amount isn't in the budget.
	if _, err := f.svc.UpdateGoal(f.ctx, f.hh, goal.ID, ledger.GoalInput{
		Name: "Emergency fund", TargetAmount: 1000, AccountID: &savings.ID,
	}); err != nil {
		t.Fatal(err)
	}
	bm, err = f.svc.BudgetMonth(f.ctx, f.hh, day)
	if err != nil {
		t.Fatal(err)
	}
	if len(bm.Savings) != 0 {
		t.Errorf("savings lines = %+v, want none", bm.Savings)
	}
}

func TestIncomeAccountSetting(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 0)

	got, err := f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &checking.ID})
	if err != nil {
		t.Fatal(err)
	}
	if got.IncomeAccountID == nil || *got.IncomeAccountID != checking.ID {
		t.Fatalf("income account = %v, want %d", got.IncomeAccountID, checking.ID)
	}

	other := newFixture(t)
	theirs := other.account("Theirs", models.AccountChecking, 0)
	_, err = f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &theirs.ID})
	wantInvalid(t, err)

	// Archiving the account un-chooses it rather than leaving income going nowhere.
	if err := f.svc.SetAccountArchived(f.ctx, f.hh, checking.ID, true); err != nil {
		t.Fatal(err)
	}
	got, err = f.svc.GetSettings(f.ctx, f.hh)
	if err != nil {
		t.Fatal(err)
	}
	if got.IncomeAccountID != nil {
		t.Errorf("archived income account still chosen: %d", *got.IncomeAccountID)
	}
	_, err = f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &checking.ID})
	wantInvalid(t, err)
}

// Money meant for savings that leaves the income account as spending counts
// against the month's savings, split by monthly amount — once, even when it
// was first pulled back out of savings.
func TestSavingsShortfallFromIncomeAccount(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 0)
	emergency := f.account("Emergency", models.AccountSavings, 0)
	vacation := f.account("Vacation", models.AccountSavings, 0)
	pay := f.category("Pay", models.KindIncome)
	food := f.category("Food", models.KindExpense)
	day := ledger.Household{Timezone: "America/Denver"}.Today().Format(models.DateOnly)

	if _, err := f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &checking.ID}); err != nil {
		t.Fatal(err)
	}
	five, twoFifty := 500.0, 250.0
	for _, g := range []ledger.GoalInput{
		{Name: "Emergency", TargetAmount: 5000, AccountID: &emergency.ID, MonthlyAmount: &five},
		{Name: "Vacation", TargetAmount: 3000, AccountID: &vacation.ID, MonthlyAmount: &twoFifty},
	} {
		if _, err := f.svc.CreateGoal(f.ctx, f.hh, g); err != nil {
			t.Fatal(err)
		}
	}

	// $3,000 in and $750 planned for savings leaves $2,250 to spend.
	f.txn(checking.ID, models.KindIncome, day, 3000, &pay.ID)
	f.transfer(checking.ID, emergency.ID, 500, day)
	f.txn(checking.ID, models.KindExpense, day, 2400, &food.ID)

	type view struct {
		Total float64
		Lines map[string][2]float64 // moved, overspent
	}
	month := func() view {
		t.Helper()
		bm, err := f.svc.BudgetMonth(f.ctx, f.hh, day)
		if err != nil {
			t.Fatal(err)
		}
		out := view{Total: bm.SavingsShortfall, Lines: map[string][2]float64{}}
		for _, l := range bm.Savings {
			out.Lines[l.Name] = [2]float64{l.Moved, l.Overspent}
		}
		return out
	}

	got := month()
	money(t, "shortfall", got.Total, 150)
	money(t, "emergency's share", got.Lines["Emergency"][1], 100)
	money(t, "vacation's share", got.Lines["Vacation"][1], 50)

	// Pulling $100 back out of savings lowers Emergency's month by $100 — and
	// only that: it isn't also counted as spending from the income account.
	f.transfer(emergency.ID, checking.ID, 100, day)
	got = month()
	money(t, "emergency moved after pulling back", got.Lines["Emergency"][0], 400)
	money(t, "shortfall after pulling back", got.Total, 50)

	// Expected income counts for the current month, so a paycheck still to come
	// isn't read as overspending.
	f.setIncomePlan(6000, day[:7])
	money(t, "shortfall with more income expected", month().Total, 0)
}

// A long-term goal's monthly share applies from the month it's set for until
// changed, and a change leaves earlier months as they were.
func TestLongTermGoalPlanByMonth(t *testing.T) {
	f := newFixture(t)
	savings := f.account("Savings", models.AccountSavings, 0)
	today := ledger.Household{Timezone: "America/Denver"}.Today()
	thisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	ym := func(n int) string { return thisMonth.AddDate(0, n, 0).Format("2006-01") }
	lines := func(n int) map[string]float64 {
		t.Helper()
		bm, err := f.svc.BudgetMonth(f.ctx, f.hh, ym(n))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]float64{}
		for _, l := range bm.Savings {
			out[l.Name] = l.Monthly
		}
		return out
	}
	planRows := func(goalID int) int {
		t.Helper()
		var n int
		if err := f.svc.DB().QueryRow(`SELECT COUNT(*) FROM goal_plans WHERE goal_id = $1`, goalID).Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	input := func(amount *float64, from string) ledger.GoalInput {
		return ledger.GoalInput{Name: "House", TargetAmount: 20000, AccountID: &savings.ID,
			MonthlyAmount: amount, MonthlyFrom: &from}
	}
	amt := func(v float64) *float64 { return &v }

	g, err := f.svc.CreateGoal(f.ctx, f.hh, input(amt(300), ym(1)))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lines(0)["House"]; ok {
		t.Error("a plan starting next month shows this month")
	}
	money(t, "next month", lines(1)["House"], 300)

	if _, err := f.svc.UpdateGoal(f.ctx, f.hh, g.ID, input(amt(400), ym(2))); err != nil {
		t.Fatal(err)
	}
	money(t, "next month keeps 300", lines(1)["House"], 300)
	money(t, "the month after is 400", lines(2)["House"], 400)

	// Saving it again with what's already in force writes nothing.
	if _, err := f.svc.UpdateGoal(f.ctx, f.hh, g.ID, input(amt(300), ym(1))); err != nil {
		t.Fatal(err)
	}
	if n := planRows(g.ID); n != 2 {
		t.Errorf("plan rows after a no-op save = %d, want 2", n)
	}
	money(t, "later change survives a no-op save", lines(2)["House"], 400)

	// Clearing it stops the share from that month on.
	if _, err := f.svc.UpdateGoal(f.ctx, f.hh, g.ID, input(nil, ym(3))); err != nil {
		t.Fatal(err)
	}
	if _, ok := lines(3)["House"]; ok {
		t.Error("a stopped plan still shows")
	}
	money(t, "before the stop", lines(2)["House"], 400)

	got, err := f.svc.GetGoal(f.ctx, f.hh, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.MonthlyAmount != nil {
		t.Errorf("stopped goal still reports a monthly amount: %v", *got.MonthlyAmount)
	}
}

// A monthly goal belongs to its month: it shows only there, counts only money
// added inside it, and isn't one of the long-term goals.
func TestMonthlyGoal(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 5000)
	savings := f.account("Savings", models.AccountSavings, 0)
	today := ledger.Household{Timezone: "America/Denver"}.Today()
	thisMonth := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC)
	next := thisMonth.AddDate(0, 1, 0)
	nextYM := next.Format("2006-01")

	g, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Refill", TargetAmount: 1000, AccountID: &savings.ID, Month: &nextYM,
	})
	if err != nil {
		t.Fatal(err)
	}
	if g.Month == nil || *g.Month != next.Format(models.DateOnly) {
		t.Fatalf("month = %v, want %s", g.Month, next.Format(models.DateOnly))
	}

	f.transfer(checking.ID, savings.ID, 200, today.Format(models.DateOnly)) // before its month
	f.transfer(checking.ID, savings.ID, 600, next.Format(models.DateOnly))
	f.transfer(checking.ID, savings.ID, 50, next.AddDate(0, 1, 0).Format(models.DateOnly)) // after it

	g, err = f.svc.GetGoal(f.ctx, f.hh, g.ID)
	if err != nil {
		t.Fatal(err)
	}
	money(t, "counts only inside its month", g.Saved, 600)

	for n, want := range map[int]bool{0: false, 1: true, 2: false} {
		bm, err := f.svc.BudgetMonth(f.ctx, f.hh, thisMonth.AddDate(0, n, 0).Format("2006-01"))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, l := range bm.Savings {
			if l.GoalID == g.ID {
				found = true
				money(t, "line amount is the target", l.Monthly, 1000)
				money(t, "moved in its month", l.Moved, 600)
				if l.GoalMonth == nil {
					t.Error("a monthly goal's line carries no month")
				}
			}
		}
		if found != want {
			t.Errorf("month +%d: line present = %v, want %v", n, found, want)
		}
	}

	goals, err := f.svc.ListGoals(f.ctx, f.hh)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 0 {
		t.Errorf("long-term list includes the monthly goal: %+v", goals)
	}

	// Its kind is fixed, and it can't also take a monthly share.
	_, err = f.svc.UpdateGoal(f.ctx, f.hh, g.ID, ledger.GoalInput{Name: "Refill", TargetAmount: 1000})
	wantInvalid(t, err)
	amount := 100.0
	_, err = f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Both", TargetAmount: 1000, Month: &nextYM, MonthlyAmount: &amount,
	})
	wantInvalid(t, err)
}

// Goals sharing the income account fill from income in priority order, each
// share of the month before any target, and spending past the free money drains
// them from the lowest priority up. (Targets equal to the shares keep the rest
// of each paycheck free.)
func TestGoalsShareTheIncomeAccount(t *testing.T) {
	f := newFixture(t)
	joint := f.account("Joint", models.AccountChecking, 0)
	pay := f.category("Pay", models.KindIncome)
	food := f.category("Food", models.KindExpense)
	day := ledger.Household{Timezone: "America/Denver"}.Today().Format(models.DateOnly)
	if _, err := f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &joint.ID}); err != nil {
		t.Fatal(err)
	}
	five, three := 500.0, 300.0
	var ids []int
	for _, g := range []ledger.GoalInput{
		{Name: "Emergency", TargetAmount: 500, AccountID: &joint.ID, MonthlyAmount: &five},
		{Name: "Vacation", TargetAmount: 300, AccountID: &joint.ID, MonthlyAmount: &three},
	} {
		created, err := f.svc.CreateGoal(f.ctx, f.hh, g)
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, created.ID)
	}
	saved := func() map[string][2]float64 { // saved, overspent
		t.Helper()
		bm, err := f.svc.BudgetMonth(f.ctx, f.hh, day)
		if err != nil {
			t.Fatal(err)
		}
		out := map[string][2]float64{}
		for _, l := range bm.Savings {
			out[l.Name] = [2]float64{l.Saved, l.Overspent}
		}
		return out
	}

	f.txn(joint.ID, models.KindIncome, day, 600, &pay.ID)
	got := saved()
	money(t, "emergency first", got["Emergency"][0], 500)
	money(t, "vacation gets the rest", got["Vacation"][0], 100)

	f.txn(joint.ID, models.KindIncome, day, 3000, &pay.ID)
	got = saved()
	money(t, "emergency is full", got["Emergency"][0], 500)
	money(t, "vacation is full", got["Vacation"][0], 300)

	// $2,800 is free; spending $3,000 takes $200 from Vacation, the lower one.
	f.txn(joint.ID, models.KindExpense, day, 3000, &food.ID)
	got = saved()
	money(t, "emergency untouched", got["Emergency"][0], 500)
	money(t, "vacation drained", got["Vacation"][0], 100)
	money(t, "no shortfall charged on top", got["Vacation"][1], 0)

	// Vacation's month lists its part of each paycheck and of the spending.
	activity, err := f.svc.GoalActivity(f.ctx, f.hh, ids[1], day)
	if err != nil {
		t.Fatal(err)
	}
	if len(activity) != 3 {
		t.Fatalf("vacation's activity = %+v, want 3 rows", activity)
	}
	money(t, "newest first: the spending", activity[0].Amount, -200)
	money(t, "the whole expense", activity[0].Transaction.Amount, -3000)
	money(t, "second paycheck", activity[1].Amount, 200)
	money(t, "first paycheck", activity[2].Amount, 100)

	// Its whole life is the same rows here, and sums to what it holds.
	whole, err := f.svc.GoalActivity(f.ctx, f.hh, ids[1], ledger.GoalActivityAll)
	if err != nil {
		t.Fatal(err)
	}
	var held float64
	for _, a := range whole {
		held += a.Amount
	}
	if len(whole) != 3 {
		t.Fatalf("vacation's whole activity = %+v, want 3 rows", whole)
	}
	money(t, "sums to what the goal holds", held, got["Vacation"][0])

	// Swap them: now Emergency is drained first.
	if err := f.svc.ReorderGoals(f.ctx, f.hh, []int{ids[1], ids[0]}); err != nil {
		t.Fatal(err)
	}
	got = saved()
	money(t, "vacation keeps its share now", got["Vacation"][0], 300)
	money(t, "emergency drained instead", got["Emergency"][0], 300)

	goals, err := f.svc.ListGoals(f.ctx, f.hh)
	if err != nil {
		t.Fatal(err)
	}
	if len(goals) != 2 || goals[0].ID != ids[1] || goals[0].Priority >= goals[1].Priority {
		t.Errorf("goals not listed in the new order: %+v", goals)
	}
}

// Reordering a few goals keeps them in the places they held among the rest.
func TestReorderGoals(t *testing.T) {
	f := newFixture(t)
	var ids []int
	for _, name := range []string{"A", "B", "C", "D"} {
		g, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{Name: name, TargetAmount: 100})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, g.ID)
	}
	if err := f.svc.ReorderGoals(f.ctx, f.hh, []int{ids[3], ids[1]}); err != nil {
		t.Fatal(err)
	}
	goals, err := f.svc.ListGoals(f.ctx, f.hh)
	if err != nil {
		t.Fatal(err)
	}
	var names string
	for _, g := range goals {
		names += g.Name
	}
	if names != "ADCB" {
		t.Errorf("order = %s, want ADCB", names)
	}

	wantInvalid(t, f.svc.ReorderGoals(f.ctx, f.hh, []int{ids[0], ids[0]}))
	other := newFixture(t)
	theirs, err := other.svc.CreateGoal(other.ctx, other.hh, ledger.GoalInput{Name: "X", TargetAmount: 1})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.svc.ReorderGoals(f.ctx, f.hh, []int{ids[0], theirs.ID}); err != ledger.ErrNotFound {
		t.Errorf("another household's goal: err = %v, want not found", err)
	}
}

// A month's Savings line says what was really added to its account, not just
// what its goal took: money past the goals on the account falls through to the
// account's last line. Not on the income account: there the extra is pay.
func TestSavingsLineShowsMoneyAddedPastTheGoal(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 10000)
	house := f.account("House Fund", models.AccountSavings, 0)
	if _, err := f.svc.UpdateSettings(f.ctx, f.hh, ledger.Settings{IncomeAccountID: &checking.ID}); err != nil {
		t.Fatal(err)
	}
	today := ledger.Household{Timezone: "America/Denver"}.Today()
	next := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	nextYM := next.Format("2006-01")

	// A long-term goal with no plan takes whatever its month's goals leave.
	if _, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Down payment", TargetAmount: 50000, AccountID: &house.ID,
	}); err != nil {
		t.Fatal(err)
	}
	monthly, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "House this month", TargetAmount: 100, AccountID: &house.ID, Month: &nextYM,
	})
	if err != nil {
		t.Fatal(err)
	}
	onIncome, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Cushion", TargetAmount: 50, AccountID: &checking.ID, Month: &nextYM,
	})
	if err != nil {
		t.Fatal(err)
	}
	f.transfer(checking.ID, house.ID, 600, next.Format(models.DateOnly))
	pay := f.category("Pay", models.KindIncome)
	f.txn(checking.ID, models.KindIncome, next.Format(models.DateOnly), 2000, &pay.ID)

	bm, err := f.svc.BudgetMonth(f.ctx, f.hh, nextYM)
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range bm.Savings {
		switch l.GoalID {
		case monthly.ID:
			money(t, "goal's part", l.Moved, 100)
			money(t, "added to its account", l.Added, 600)
		case onIncome.ID:
			money(t, "income account goal's part", l.Moved, 50)
			money(t, "income account added", l.Added, 50)
		}
	}
}

// A monthly goal counting toward a long-term goal is that month's chunk of it:
// the money that fills it fills the long-term goal too, and the long-term
// goal's own plan line steps aside for the month. The link only reaches a
// long-term goal on the same account.
func TestMonthlyGoalCountsTowardLongTerm(t *testing.T) {
	f := newFixture(t)
	checking := f.account("Checking", models.AccountChecking, 10000)
	house := f.account("House Fund", models.AccountSavings, 0)
	other := f.account("Other", models.AccountSavings, 0)
	today := ledger.Household{Timezone: "America/Denver"}.Today()
	next := time.Date(today.Year(), today.Month(), 1, 0, 0, 0, 0, time.UTC).AddDate(0, 1, 0)
	nextYM := next.Format("2006-01")

	plan := 250.0
	down, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Down payment", TargetAmount: 50000, AccountID: &house.ID, MonthlyAmount: &plan,
	})
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "House this month", TargetAmount: 400, AccountID: &house.ID, Month: &nextYM,
		ParentID: &down.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if chunk.ParentID == nil || *chunk.ParentID != down.ID || chunk.ParentName == nil {
		t.Fatalf("parent = %v %v", chunk.ParentID, chunk.ParentName)
	}
	f.transfer(checking.ID, house.ID, 600, next.Format(models.DateOnly))

	down, err = f.svc.GetGoal(f.ctx, f.hh, down.ID)
	if err != nil {
		t.Fatal(err)
	}
	money(t, "long-term goal holds the chunk and the rest", down.Saved, 600)

	bm, err := f.svc.BudgetMonth(f.ctx, f.hh, nextYM)
	if err != nil {
		t.Fatal(err)
	}
	if len(bm.Savings) != 1 || bm.Savings[0].GoalID != chunk.ID {
		t.Fatalf("savings lines = %+v, want only the month's chunk", bm.Savings)
	}
	money(t, "chunk", bm.Savings[0].Moved, 400)
	money(t, "chunk's line shows all added", bm.Savings[0].Added, 600)

	// Only a monthly goal, toward a long-term goal on the same account.
	_, err = f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Wrong account", TargetAmount: 100, AccountID: &other.ID, Month: &nextYM, ParentID: &down.ID,
	})
	wantInvalid(t, err)
	_, err = f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Toward a month", TargetAmount: 100, AccountID: &house.ID, Month: &nextYM, ParentID: &chunk.ID,
	})
	wantInvalid(t, err)
	_, err = f.svc.CreateGoal(f.ctx, f.hh, ledger.GoalInput{
		Name: "Long-term child", TargetAmount: 100, AccountID: &house.ID, ParentID: &down.ID,
	})
	wantInvalid(t, err)
}
