package ledger

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/cwnelson/fangorn/internal/models"
)

// goalMoney is which of a goal account's transactions count as money added:
// transfers in, and income deposited there directly — but not what the account
// earned by itself: interest and money market dividends (source 'interest'),
// stock and fund dividends (source 'dividend', or typed in under the Dividends
// or Interest category), and market growth, which isn't a transaction at all.
// A Roth's dividends aren't contributions, and a goal there tracks what was put
// in. Only positive rows matter; everything leaving the account is replayed the
// same way.
const goalMoney = `(t.kind = 'transfer' OR (t.kind = 'income'
	AND t.source NOT IN ('interest', 'dividend')
	AND NOT EXISTS (SELECT 1 FROM categories c WHERE c.id = t.category_id
	                AND lower(btrim(c.name)) IN ('dividends', 'interest'))))`

// A goal's target is how much to ADD, not a balance to reach. There are two
// kinds: a long-term goal counts from the day it started, and a monthly goal
// (goals.month set) counts only inside its month. Progress comes from one of two
// places depending on how the goal is set up:
//
//   - Linked to an account: its share of that account's money, from replaying
//     the account against every goal linked to it (goalFills, internal/goalfill).
//     Money added fills the goals in priority order, and money leaving comes off
//     the lowest priority first once the account's free money runs out. So
//     several goals can share an account, including the one income lands in.
//     goalSelect leaves saved at 0 for these; withFills fills it in.
//   - Unlinked: the sum of explicit contributions, for goals spread across
//     accounts or held partly in cash.
//
// A long-term goal's monthly_amount is its latest plan row: the share it takes
// from each month's budget from monthly_from on (see goal_plans).
const goalSelect = `
	SELECT g.id, g.name, g.target_amount, g.target_date, g.account_id, a.name AS account_name,
	       g.notes, g.achieved_at IS NOT NULL AS achieved,
	       CASE
	         WHEN g.account_id IS NOT NULL THEN 0
	         ELSE COALESCE((
	                SELECT SUM(gc.amount) FROM goal_contributions gc
	                WHERE gc.goal_id = g.id
	                  AND (g.month IS NULL
	                       OR (gc.date >= g.month AND gc.date < g.month + INTERVAL '1 month'))
	              ), 0)
	       END AS saved,
	       g.started_on, p.amount AS monthly_amount, p.effective_from AS monthly_from, g.month,
	       g.priority, g.parent_id, pg.name AS parent_name
	FROM goals g
	LEFT JOIN accounts a ON a.id = g.account_id
	LEFT JOIN goals pg ON pg.id = g.parent_id
	LEFT JOIN LATERAL (
	  SELECT gp.amount, gp.effective_from FROM goal_plans gp
	  WHERE gp.goal_id = g.id ORDER BY gp.effective_from DESC LIMIT 1
	) p ON true`

func scanGoal(rows interface{ Scan(...any) error }) (models.Goal, error) {
	var g models.Goal
	var accountName, notes sql.NullString
	var accountID sql.NullInt64
	var targetDate sql.NullTime
	var startedOn time.Time
	var monthly sql.NullFloat64
	var monthlyFrom, month sql.NullTime
	var parentID sql.NullInt64
	var parentName sql.NullString

	err := rows.Scan(&g.ID, &g.Name, &g.TargetAmount, &targetDate, &accountID,
		&accountName, &notes, &g.Achieved, &g.Saved, &startedOn, &monthly, &monthlyFrom, &month, &g.Priority,
		&parentID, &parentName)
	if err != nil {
		return g, err
	}
	g.ParentID = intPtr(parentID)
	g.ParentName = strPtr(parentName)
	g.StartedOn = dateStr(startedOn)
	g.Month = dateStrPtr(month)
	// A stop row leaves the latest plan with no amount: no monthly share.
	if monthly.Valid {
		m := monthly.Float64
		g.MonthlyAmount = &m
		g.MonthlyFrom = dateStrPtr(monthlyFrom)
	}
	g.TargetDate = dateStrPtr(targetDate)
	g.AccountID = intPtr(accountID)
	g.AccountName = strPtr(accountName)
	g.Notes = strPtr(notes)
	return g, nil
}

// ListGoals returns the long-term goals. A monthly goal lives in its month's
// budget (BudgetMonth.Savings), not here.
func (s *Service) ListGoals(ctx context.Context, householdID int) ([]models.Goal, error) {
	rows, err := s.db.QueryContext(ctx,
		goalSelect+` WHERE g.household_id = $1 AND g.month IS NULL
		 ORDER BY g.achieved_at IS NOT NULL, g.priority, g.id`,
		householdID)
	if err != nil {
		return nil, fmt.Errorf("listing goals: %w", err)
	}
	defer rows.Close()

	out := []models.Goal{}
	for rows.Next() {
		g, err := scanGoal(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning goal: %w", err)
		}
		out = append(out, g)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.withFills(ctx, householdID, out)
}

// withFills sets Saved on the goals linked to an account.
func (s *Service) withFills(ctx context.Context, householdID int, goals []models.Goal) error {
	fills, err := s.goalFills(ctx, householdID)
	if err != nil {
		return err
	}
	for i := range goals {
		if f, ok := fills[goals[i].ID]; ok {
			goals[i].Saved = f.Saved
		}
	}
	return nil
}

func (s *Service) GetGoal(ctx context.Context, householdID, id int) (models.Goal, error) {
	row := s.db.QueryRowContext(ctx,
		goalSelect+` WHERE g.household_id = $1 AND g.id = $2`, householdID, id)

	g, err := scanGoal(row)
	if err == sql.ErrNoRows {
		return g, ErrNotFound
	}
	if err != nil {
		return g, fmt.Errorf("fetching goal: %w", err)
	}
	one := []models.Goal{g}
	err = s.withFills(ctx, householdID, one)
	return one[0], err
}

type GoalInput struct {
	Name         string  `json:"name"`
	TargetAmount float64 `json:"target_amount"`
	TargetDate   *string `json:"target_date"`
	AccountID    *int    `json:"account_id"`
	Notes        *string `json:"notes"`
	// Month ("YYYY-MM" or a date in it) makes a monthly goal for that month
	// only; nil for a long-term goal. A goal's kind can't change once created.
	Month *string `json:"month"`
	// MonthlyAmount is a long-term goal's monthly share of the budget, applying
	// from MonthlyFrom (default: this month) until changed; nil for none.
	MonthlyAmount *float64 `json:"monthly_amount"`
	MonthlyFrom   *string  `json:"monthly_from"`
	// ParentID, on a monthly goal, is the long-term goal on the same account it
	// counts toward (it is that month's chunk of it); nil for none.
	ParentID *int `json:"parent_id"`
}

func (in *GoalInput) normalize() error {
	in.Name = strings.TrimSpace(in.Name)
	if in.Name == "" {
		return invalid("name is required")
	}
	if in.TargetAmount <= 0 {
		return invalid("target_amount must be greater than zero")
	}
	if in.MonthlyAmount != nil && *in.MonthlyAmount <= 0 {
		in.MonthlyAmount = nil
	}
	in.Month = trimmedOrNil(in.Month)
	if in.Month != nil && in.MonthlyAmount != nil {
		return invalid("a monthly goal is its month's amount; it has no monthly share of its own")
	}
	if in.ParentID != nil && *in.ParentID == 0 {
		in.ParentID = nil
	}
	if in.ParentID != nil && in.Month == nil {
		return invalid("only a monthly goal can count toward a long-term goal")
	}
	if in.TargetDate != nil && *in.TargetDate != "" {
		if _, err := models.ParseDate(*in.TargetDate); err != nil {
			return invalid("target_date must be YYYY-MM-DD")
		}
	} else {
		in.TargetDate = nil
	}
	return nil
}

// assertParent checks that a monthly goal's parent is one of the household's
// long-term goals, saving into the same account: the money it counts is the
// money that fills the monthly goal, so it has to be on the same account.
func (s *Service) assertParent(ctx context.Context, householdID int, in GoalInput) error {
	if in.ParentID == nil {
		return nil
	}
	if in.AccountID == nil {
		return invalid("a goal tracked by hand can't count toward another goal")
	}
	var month sql.NullTime
	var accountID sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT month, account_id FROM goals WHERE household_id = $1 AND id = $2`,
		householdID, *in.ParentID).Scan(&month, &accountID)
	if errors.Is(err, sql.ErrNoRows) {
		return invalid("that goal doesn't exist")
	}
	if err != nil {
		return fmt.Errorf("loading the goal it counts toward: %w", err)
	}
	if month.Valid {
		return invalid("a monthly goal can only count toward a long-term goal")
	}
	if !accountID.Valid || int(accountID.Int64) != *in.AccountID {
		return invalid("it can only count toward a long-term goal saving into the same account")
	}
	return nil
}

func (s *Service) CreateGoal(ctx context.Context, householdID int, in GoalInput) (models.Goal, error) {
	if err := in.normalize(); err != nil {
		return models.Goal{}, err
	}
	if in.AccountID != nil {
		if err := s.assertAccount(ctx, householdID, *in.AccountID); err != nil {
			return models.Goal{}, err
		}
	}
	if err := s.assertParent(ctx, householdID, in); err != nil {
		return models.Goal{}, err
	}

	// A goal counts what's added from today, in the household's calendar, and
	// comes last in the order until moved up.
	household, err := s.household(ctx, householdID)
	if err != nil {
		return models.Goal{}, err
	}
	today := household.Today()
	month, from, err := goalMonths(in, today)
	if err != nil {
		return models.Goal{}, err
	}

	var id int
	err = s.inTx(func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`INSERT INTO goals (household_id, name, target_amount, target_date, account_id, notes,
			                    started_on, month, parent_id, priority)
			 VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,
			         (SELECT COALESCE(MAX(priority), 0) + 1 FROM goals WHERE household_id = $1))
			 RETURNING id`,
			householdID, in.Name, in.TargetAmount, nullStr(in.TargetDate),
			nullInt(in.AccountID), nullStr(in.Notes), today.Format(models.DateOnly), nullStr(month),
			nullInt(in.ParentID),
		).Scan(&id); err != nil {
			return fmt.Errorf("creating goal: %w", err)
		}
		if month == nil {
			return setGoalPlan(ctx, tx, id, from, in.MonthlyAmount)
		}
		return nil
	})
	if err != nil {
		return models.Goal{}, err
	}
	return s.GetGoal(ctx, householdID, id)
}

func (s *Service) UpdateGoal(ctx context.Context, householdID, id int, in GoalInput) (models.Goal, error) {
	if err := in.normalize(); err != nil {
		return models.Goal{}, err
	}
	if in.AccountID != nil {
		if err := s.assertAccount(ctx, householdID, *in.AccountID); err != nil {
			return models.Goal{}, err
		}
	}
	if err := s.assertParent(ctx, householdID, in); err != nil {
		return models.Goal{}, err
	}

	household, err := s.household(ctx, householdID)
	if err != nil {
		return models.Goal{}, err
	}
	month, from, err := goalMonths(in, household.Today())
	if err != nil {
		return models.Goal{}, err
	}

	err = s.inTx(func(tx *sql.Tx) error {
		var current sql.NullTime
		err := tx.QueryRowContext(ctx,
			`SELECT month FROM goals WHERE household_id = $1 AND id = $2 FOR UPDATE`,
			householdID, id).Scan(&current)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return fmt.Errorf("loading goal: %w", err)
		}
		if current.Valid != (month != nil) {
			return invalid("a goal can't switch between long-term and a single month; make a new one instead")
		}

		if _, err := tx.ExecContext(ctx,
			`UPDATE goals SET name = $1, target_amount = $2, target_date = $3,
			        account_id = $4, notes = $5, month = $6, parent_id = $9, updated_at = NOW()
			 WHERE household_id = $7 AND id = $8`,
			in.Name, in.TargetAmount, nullStr(in.TargetDate), nullInt(in.AccountID),
			nullStr(in.Notes), nullStr(month), householdID, id, nullInt(in.ParentID)); err != nil {
			return fmt.Errorf("updating goal: %w", err)
		}
		if month == nil {
			return setGoalPlan(ctx, tx, id, from, in.MonthlyAmount)
		}
		return nil
	})
	if err != nil {
		return models.Goal{}, err
	}
	return s.GetGoal(ctx, householdID, id)
}

// goalMonths resolves a goal input's months against the household's today: the
// month a monthly goal belongs to (nil for long-term), and the month a
// long-term goal's plan change applies from (default: this month).
func goalMonths(in GoalInput, today time.Time) (month *string, from string, err error) {
	if in.Month != nil {
		m, err := monthStartOf(*in.Month, today)
		if err != nil {
			return nil, "", err
		}
		return &m, "", nil
	}
	f := ""
	if in.MonthlyFrom != nil {
		f = *in.MonthlyFrom
	}
	from, err = monthStartOf(f, today)
	return nil, from, err
}

// setGoalPlan sets a long-term goal's monthly share from a month on, the way a
// budget change applies: from that month until the next change. Setting what's
// already in force writes nothing — so saving a goal to rename it doesn't
// disturb its plan — and a real change drops any later ones, since it's meant
// "from here on". A nil amount stops the monthly share from that month.
func setGoalPlan(ctx context.Context, tx *sql.Tx, goalID int, from string, amount *float64) error {
	var current sql.NullFloat64
	err := tx.QueryRowContext(ctx,
		`SELECT amount FROM goal_plans WHERE goal_id = $1 AND effective_from <= $2::date
		 ORDER BY effective_from DESC LIMIT 1`, goalID, from).Scan(&current)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("reading goal plan: %w", err)
	}
	if (amount == nil && !current.Valid) || (amount != nil && current.Valid && round2(*amount) == round2(current.Float64)) {
		return nil
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM goal_plans WHERE goal_id = $1 AND effective_from > $2::date`, goalID, from); err != nil {
		return fmt.Errorf("clearing later plan changes: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO goal_plans (goal_id, effective_from, amount) VALUES ($1, $2, $3)
		 ON CONFLICT (goal_id, effective_from) DO UPDATE SET amount = EXCLUDED.amount`,
		goalID, from, nullFloat(amount)); err != nil {
		return fmt.Errorf("saving goal plan: %w", err)
	}
	return nil
}

// ReorderGoals puts the given goals in the given order, first = highest
// priority. The goals keep the places they already held among the household's
// goals — so reordering one month's savings lines, or just the long-term goals,
// leaves every other goal where it was — and the whole order is renumbered.
func (s *Service) ReorderGoals(ctx context.Context, householdID int, ids []int) error {
	if len(ids) == 0 {
		return invalid("ids is required")
	}
	moving := map[int]bool{}
	for _, id := range ids {
		if moving[id] {
			return invalid("goal %d is listed twice", id)
		}
		moving[id] = true
	}
	return s.inTx(func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx,
			`SELECT id FROM goals WHERE household_id = $1 ORDER BY priority, id FOR UPDATE`, householdID)
		if err != nil {
			return fmt.Errorf("loading goal order: %w", err)
		}
		var order []int
		for rows.Next() {
			var id int
			if err := rows.Scan(&id); err != nil {
				rows.Close()
				return fmt.Errorf("scanning goal order: %w", err)
			}
			order = append(order, id)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		found, next := 0, 0
		for i, id := range order {
			if moving[id] {
				order[i] = ids[next]
				next++
				found++
			}
		}
		if found != len(ids) {
			return ErrNotFound
		}
		for i, id := range order {
			if _, err := tx.ExecContext(ctx,
				`UPDATE goals SET priority = $1 WHERE household_id = $2 AND id = $3`,
				i+1, householdID, id); err != nil {
				return fmt.Errorf("saving goal order: %w", err)
			}
		}
		return nil
	})
}

func (s *Service) SetGoalAchieved(ctx context.Context, householdID, id int, achieved bool) error {
	q := `UPDATE goals SET achieved_at = NULL, updated_at = NOW() WHERE household_id = $1 AND id = $2`
	if achieved {
		q = `UPDATE goals SET achieved_at = NOW(), updated_at = NOW() WHERE household_id = $1 AND id = $2`
	}
	res, err := s.db.ExecContext(ctx, q, householdID, id)
	if err != nil {
		return fmt.Errorf("updating goal: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Service) DeleteGoal(ctx context.Context, householdID, id int) error {
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM goals WHERE household_id = $1 AND id = $2`, householdID, id)
	if err != nil {
		return fmt.Errorf("deleting goal: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

type ContributionInput struct {
	Date   string  `json:"date"`
	Amount float64 `json:"amount"`
	Note   *string `json:"note"`
}

// AddContribution records manual progress toward an unlinked goal.
func (s *Service) AddContribution(ctx context.Context, householdID, goalID int, in ContributionInput) (models.Goal, error) {
	goal, err := s.GetGoal(ctx, householdID, goalID)
	if err != nil {
		return models.Goal{}, err
	}
	if goal.AccountID != nil {
		return models.Goal{}, invalid("this goal counts transfers into its account; move the money with a transfer instead")
	}
	if in.Amount == 0 {
		return models.Goal{}, invalid("amount must not be zero")
	}
	if in.Date == "" {
		in.Date = time.Now().Format(models.DateOnly)
	}
	if _, err := models.ParseDate(in.Date); err != nil {
		return models.Goal{}, invalid("date must be YYYY-MM-DD")
	}

	_, err = s.db.ExecContext(ctx,
		`INSERT INTO goal_contributions (goal_id, date, amount, note) VALUES ($1,$2,$3,$4)`,
		goalID, in.Date, in.Amount, nullStr(in.Note))
	if err != nil {
		return models.Goal{}, fmt.Errorf("recording contribution: %w", err)
	}
	return s.GetGoal(ctx, householdID, goalID)
}
