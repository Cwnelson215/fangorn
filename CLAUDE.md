# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## What This Repo Is

A **family finance app kept on paper**. You enter each account's starting balance, and everyone in
the household logs transactions by hand from there — nothing connects to a bank. It tracks accounts
and running balances, categorized income and spending, transfers between your own accounts,
recurring subscriptions and scheduled transfers that post themselves, monthly category budgets,
savings goals, net worth over time, and investment accounts whose holdings (stocks, ETFs, mutual
funds) are priced automatically. A photographed receipt is read by Claude and posts itself as an
expense when it can be matched unambiguously, or waits for review when it can't. The **Ask** page
is a chat with Claude that answers questions about all of it through read-only lookups. Go backend,
SvelteKit frontend with D3 visualizations.

It **used** to sync real accounts through the Teller API, import CSV statements, and scrape bank
notification emails out of Gmail. That code is not deleted — it lives in `_deprecated/`, which the
Go toolchain ignores because the directory name starts with `_`. See `_deprecated/README.md`.

## Tech Stack

- **Backend:** Go (stdlib `net/http`, `database/sql` + `lib/pq`, `golang-migrate`) — no ORM, no
  router library, no DI framework. Raw SQL, written out.
- **Frontend:** SvelteKit (Svelte 5 runes), TypeScript, D3. Static adapter — a pure SPA that the Go
  binary embeds and serves. No Tailwind, no component library.
- **Database:** PostgreSQL
- **Infrastructure:** the k3s cluster on `bulbasaur` — GHCR image, raw YAML + kustomize, Postgres in
  CloudNativePG. See "Deployment" below; AWS and Pulumi are not used.

## Commands

```bash
docker compose up -d          # Postgres for local dev
source .env && go run ./cmd/server   # backend on :3000
go test ./...                 # DB-backed ledger/scheduler tests skip unless FANGORN_TEST_DSN is set
cd frontend && npm run dev    # Vite on :5173, proxies /api and /health to :3000
cd frontend && npm run check  # svelte-check — keep this clean
cd frontend && npm test       # vitest — pure logic in src/lib (budget bar status, projections)
cd frontend && npm run build  # required before `go build`; the binary embeds frontend/build
```

`internal/ledger` and `internal/scheduler` tests run against real Postgres. Use a **disposable**
instance, never the dev volume — migration `006` drops tables:

```bash
docker run -d --rm --name fangorn-test-pg -p 55432:5432 \
  -e POSTGRES_PASSWORD=postgres -e POSTGRES_DB=fangorn_test postgres:16-alpine
export FANGORN_TEST_DSN="host=localhost port=55432 user=postgres password=postgres dbname=fangorn_test sslmode=disable"
go test ./...
```

Tests isolate by giving each one its own household (`internal/testdb`), not by truncating, so they
can share the database concurrently. Scheduler tests call `runHousehold` rather than `Tick`, which
would sweep every test's household.

## The Conventions That Matter

**1. Amounts are signed relative to the account.** Positive = money in, negative = money out.
Liability accounts (`credit_card`, `loan`) therefore carry **negative** balances. This makes both of
these correct for every account type with no special-casing:

```
balance   = starting_balance + SUM(amount)
net worth = SUM(balance)
```

The API accepts a **positive magnitude** and applies the sign from `kind` — nobody logging groceries
should have to type a minus sign. Same for account starting balances: the form asks a credit card
for "amount owed" as a positive number and negates it.

**2. A transfer is two transaction rows, not a table.** Both share a `transfer_group_id`: a negative
leg on the source, a positive leg on the destination. Each side appears in its own account's
register for free, and income/expense totals everywhere exclude `kind = 'transfer'` — moving your
own money is neither earning nor spending it. Mutations go through `ledger.CreateTransfer` /
`UpdateTransfer` / `DeleteTransfer`, which operate on the whole group in one transaction. Editing a
single leg through `/api/transactions` is rejected; deleting one leg deletes both. The form is
`TransferModal.svelte`, opened from `/transfers` and from a transfer row in Activity (which loads
the pair with `GET /api/transfers/{groupId}`).

A transfer between institutions can carry a **completion date** (`completion_date`, "Lands on"
in the form): the source leg is dated the transfer date, the destination leg the completion date.
A transfer leg dated after the household's today doesn't count toward the balance yet (`landed` in
`ledger/balances.go`), so the money leaves the source when sent and reaches the destination when it
lands; net worth dips by it in between. Interest and a cash fund's dividend replay by date, so the
destination earns from the completion date with no special case. `Transfer.in_transit` says it
hasn't landed; Drop balance is refused on an account with a leg still in transit. Goals replay
every leg landed or not (planning next month's goal with a future transfer relies on that), and
count a transfer on the day it was **sent** (`goalDate` in `ledger/goalfill.go`): money sent on
the 30th is that month's saving even if it lands on the 2nd.

**Closing an account** is the "Close this account" card on its page (`CloseAccountCard.svelte`).
*Remove remaining balance* records a transfer of the cash balance to (or, for a debt or overdraft,
from) another account, so net worth doesn't drop by money that only moved; securities have to be
sold first. Picking **No account — drop it** (after a second confirmation) calls
`ledger.DropBalance` instead: one `kind = 'adjustment'` row for −cash, uncategorized, which changes
the balance and net worth and nothing else — no income/spending total lists that kind, and the
savings shortfall excludes it explicitly. Adjustments can't be edited. *Delete account* asks for the institution to be typed (the name if none is recorded;
case and spacing ignored, `lib/closeAccount.ts`) and cascades the account's own rows, but the
other leg of each of its transfers stays on the surviving account — its balance is still true —
and lists with the missing side as `ledger.DeletedAccountName`.

**3. A trade is a `trades` row plus a cash leg.** In an `investment` or `retirement` account, a buy or sell also
writes one `kind = 'trade'` transaction on the same account (`transactions.trade_id`, composite FK
so it can't sit on another account). Cash therefore stays `starting_balance + SUM(amount)`, and
income/expense totals list kinds explicitly (today `kind IN ('income','expense','refund')`) so trades
stay out — a kind added later has to opt in rather than leak in.
`reinvest` and `opening` trades add shares with no leg. Share counts are never stored: every trade
write locks the account row and replays the whole log through `portfolio.Replay`, rejecting any sell
that exceeds shares held on its date. `trades.amount` is the real dollar figure (a "$500 of FZROX"
order isn't exactly shares × price), and cost basis comes from it.

**4. A refund is its own kind, not income.** Money coming back from something already spent on — a
return, a reimbursement, a reversed charge — is `kind = 'refund'`: positive like income, carrying the
**expense** category it came back from (enforced by `transactions_refund_has_category`). Every query
that sums spending lists it alongside expenses (`kind IN ('expense','refund')`), so `spent` nets out
with no second term, while the dashboard splits income from spending **by kind rather than by sign**
so a return isn't counted as earnings. Booking one as income instead would claim both that the full
amount was spent and that the money was earned.

A transaction's category must match its kind — `models.CategoryKindFor` maps `income`→income and
`expense`/`refund`→expense, and `assertCategory` rejects the rest. Without that check an expense
filed under an income category is accepted, moves the balance, and then appears in no budget, no
breakdown and no chart: the money gone with nothing saying where.

**5. A retirement account is an investment account with rules on top.** `type = 'retirement'`
(a Roth IRA, a 401(k)) keeps trades, holdings, prices and value history exactly like `investment`,
and always carries a `tax_treatment` (`roth` / `traditional`; nothing else may). Anything that means
"can this account hold securities" asks `models.HoldsSecurities` (frontend: `holdsSecurities` in
`lib/types.ts`) — never `type == 'investment'`, which would silently drop retirement accounts from
holdings, the investments summary or the value chart. It groups separately, and the dashboard
reports `retirement_value`, the part of net worth that can't be spent without penalties.

**6. A high-yield savings account earns interest by itself.** `type = 'high_yield_savings'` keeps a
rate history (`savings_rates`: an APY in percent from a date; the opening rate starts on the
account's `starting_balance_date`). Once a month is over, the scheduler posts its interest as an
`income` transaction (`source = 'interest'`, dated the month's last day, category **Interest**,
created if missing): accrued a day at a time — each day's closing balance × the rate in effect that
day (the APY's monthly rate ÷ the days in the month), so a deposit on the 20th earns from the 20th
and a level balance earns exactly balance × the monthly rate. The math is pure, in `internal/interest`. Posting is idempotent like the recurring engine:
`interest_postings` has `UNIQUE (account_id, month)`, is written in the same database transaction
as the interest, and keeps its row when the transaction is deleted, so deleting a month's interest
skips that month rather than reposting it. Rate changes go through `AddSavingsRate`, never the
account form, so months already posted keep the rate they earned at, and an account with rates
can't change to a type that doesn't earn on cash.

The same machinery gives an `investment` or `retirement` account an optional **cash yield** — the
money market fund its uninvested cash sits in (SPAXX at Fidelity) pays a monthly dividend. It posts
on the **cash balance only** (`dailyCashBalances`: starting balance + transactions, trade legs
included, so holdings never earn the cash rate), described "Money market dividend" under
**Dividends**. It is dated the fund's pay day, the month's **last business day** (`interest.PayDay`:
weekends, Good Friday and Memorial Day skipped — Oct 2026 ends on a Saturday, so Fidelity paid
SPAXX on Friday the 30th), and still covers the days after it; savings interest stays on the last
day. Either posts once its pay day is over, so that day's own transactions are counted.
`models.EarnsOnCash` decides which types can keep rates; a high-yield savings account
must keep at least one, an investment account may remove its last to turn the dividend off.

Better than typing it: the account names its fund (`accounts.cash_fund`, e.g. `SPAXX`) — the
**Cash sits in** field on the account form, filled in from the institution by `lib/cashfund.ts`
(Fidelity → SPAXX, Vanguard → VMFXX) and saved with the account like any other field; the account
handlers fetch its first quote and yield. The scheduler then looks the yield up at most every 12h
(`prices.Refresher.RefreshYields`, retrying a failure after 30m) into `security_yields` — shared
market data like `security_prices`, one row per day. The fund governs from `cash_fund_since`: the
starting-balance date on a new account, but **today** when a fund is added to an existing one (its
earlier months may have been entered by hand), and unchanged when the account is re-saved with the
same fund. Hand-entered rates still cover the time before, and can't be added while a fund is set.
With none before it, the fund pays its **whole first month** rather than the days from that date
(`interestRates` moves both the fund's rate and the first earning day to the month's start): the
fund pays the month to whoever holds it on the last day, and a balance entered mid-month doesn't
include what had accrued. A high-yield savings account's first month is still prorated. A money market yield is a simple annual rate, so `fundYields` converts
it to the APY whose monthly rate is exactly yield ÷ 12. The dividend is described "SPAXX dividend".

**The fund is the account's cash, so it can't also be a holding.** Fidelity lists every uninvested
dollar as a SPAXX position; here that is the cash balance ("held in SPAXX" on the Cash line).
`assertNotCashFund` refuses a trade in the account's own `cash_fund`, and an account that already
holds a fund as a position can't name it as its cash fund — the same dollars would sit on two lines
and only the cash one would earn the dividend.

**7. A stock or fund dividend is found, then confirmed — never posted by itself.** The provider's
chart events (`quotes.EventsProvider`: dividends, a fund's capital gain distributions folded into
that day's payout, and splits) give an ex-date and an amount per share, which says one is owed but
not how many shares a reinvestment bought. `prices.Refresher.RefreshDividends` looks each traded
symbol up at most every 12h into `security_dividends` (shared market data), then asks
`quotes.PayDateProvider` (Yahoo `calendarEvents`; stocks only, mutual funds have none) for the pay
date of any recent dividend still missing one. `ledger.FindDividends` raises one `dividends` row
per account, symbol and ex-date for the shares held **going into** the ex-date (`SharesAsOf` the day
before), reaching back 60 days. One that looks already typed in — income of the same amount on the
account since the ex-date, or a `reinvest` trade of the symbol — is recorded `dismissed` instead of
asked about. `DividendsCard` (dashboard, account page and `/investments`) lists the pending ones:
**Confirm** posts the estimate as income under **Dividends** (`source = 'dividend'`) dated the pay
date — today when none is published, and refused until a published one has come; **Edit** sets the
real amount and date, or marks it reinvested with the statement's share count (a mutual fund's
Confirm opens that form); **Dismiss** drops it. A reinvested one is the income **plus a `buy`** of
the same amount that day, so it counts as dividend income and the cash nets to zero — unlike a
hand-logged `reinvest` trade, which only adds shares. The posts and the status flip share one
database transaction guarded by `status = 'pending'`, and the row outlives what it posted, so a
deleted dividend isn't raised again. Money market funds are skipped — theirs is the monthly cash
dividend above.

**8. A stock split is confirmed the same way, and restates the trades.** `security_splits` holds
the ratio (`numerator`-for-`denominator`; a reverse split has the smaller numerator) and
`ledger.FindSplits` raises a `splits` row per account that held shares going into the split date.
Yahoo restates a symbol's whole price history in post-split terms, so **Apply**
(`ledger.ConfirmSplit`) does the same to the account's trades dated before the split — shares × the
ratio, price ÷ it, dollar amounts and cash legs untouched — and `SaveSplits` clears
`securities.history_from` so the stored closes are fetched again adjusted. Nothing tells whether
trades were already entered in post-split shares, which is why it asks; **Dismiss** is for that.
Until one is applied the position is valued at old shares × the new price.

**Reconcile** (Holdings card on an account page, `ReconcileModal` + pure `lib/reconcile.ts`) takes
the statement's shares, values and cash and says which line is off and why: a different share count
is a missing trade, the same shares at another value is only the price, cash is a missing dividend
or fee. It changes nothing.

An account's worth is defined **once**, in `ledger/balances.go` (`accountBalances`): cash plus net
shares × `securities.last_price`, each position **truncated** to the cent (`TRUNC`, and
`portfolio.MarketValue` in Go) — that is how Fidelity values a position, and rounding to nearest put
positions a cent over the statement. Trade amounts, which are real dollars paid, still round. `accountSelect` and `SnapshotNetWorth` join it —
don't recompute a balance anywhere else. (Goals deliberately don't: see Budgets.)

## Architecture

**App contract:** listen on `PORT` (default 3000), expose `GET /health` (dependency-free, 200) and
`GET /ready` (pings the DB, 503 when it is down).

```
cmd/server/main.go        wiring: config -> db -> migrate -> ledger service -> routes -> scheduler
internal/config/          env -> Config
internal/database/        Connect, RunMigrations, embedded migrations/
internal/models/          domain types + the enum constants; ClassForType
internal/recurring/       PURE date engine — no DB, no clock. The best-tested code here.
internal/goalfill/        PURE goal fill/drain replay — which goals on an account hold how much of its money
internal/interest/        PURE monthly interest on cash — each day's balance × that day's rate
internal/portfolio/       PURE trade-log math — replay, average cost, cent rounding, daily value series
internal/quotes/          price Provider interface + Yahoo client (network, no DB)
internal/prices/          Refresher: decides when a price is stale, fetches, saves, backs off
internal/vision/          receipt Extractor interface + Anthropic Messages API client (network, no DB)
internal/receipts/        Decide (pure: extraction -> post or hold) + Processor (claim, read, finish)
internal/assistant/       the Ask chat: streaming Messages API client, read-only ledger tools, the tool loop
internal/ledger/          every read and write against the ledger
internal/scheduler/       posts due recurring items, refreshes prices, finds dividends, snapshots net worth
internal/handlers/        HTTP layer
internal/middleware/      auth, CORS, logging
internal/crypto/          AES-GCM (unused today; kept for future invite tokens)
internal/testdb/          test-only: migrated Postgres + a fresh household per test
frontend/                 SvelteKit SPA
_deprecated/              the bank-sync era, not compiled
```

**`internal/ledger` is where SQL lives.** Handlers hold the service, not `*sql.DB`. That split
exists because balance math, transfer pairing, and recurring posting are needed by both the HTTP
layer and the background scheduler, and duplicating them is how the two drift apart.

**Tenancy:** every table carries `household_id` and every query filters on it — except
`securities` and `security_prices`, which are shared public market data (who holds what lives in
`trades`, which is scoped normally). There is one
household today and `main.go` resolves it once at boot, but the scoping is written in so adding real
users is additive rather than a rewrite.

## Budgets

A budget is a monthly spending limit on an **expense** category, versioned by `effective_from` (a
change applies from its month on; `StopBudget` writes a tombstone rather than deleting history).
Its `spent` is the month's spend net of refunds, and `scheduled` is recurring expenses in the month
not posted yet.

**Expected income is not a budget.** It is one monthly amount for the household (`income_plans`,
versioned by month like `debt_plans`; `PUT /api/income-plan`, a blank amount stops it), and
**every** income transaction counts toward it whatever its category, uncategorized included —
`BudgetMonth.income` (`expected`, `received`, `scheduled` = all recurring income still to post).
`SetBudget` rejects income categories. The budgets page shows it as one **Income** line and sums the
plan: income − budgeted spending − savings = left over. Income has no "over" (`incomePace` in
`lib/budget.ts`). The dashboard's budget widget shows spending only.

**The dashboard is one calendar month** (`GET /api/dashboard?month=`, the current one by default,
in the household's timezone; ‹ › step back through past months, never forward). Money In shows the
month's expected income, both cards compare with last month **to the same day** (`prev_from`/
`prev_to`; all of last month for a past month), and the current month's **Left this month** is
net + recurring income − recurring expenses still to post (`scheduledSpend`, uncategorized
expenses included under key `uncategorized`). A past month shows plain Net.

**The monthly flow:** income lands in one account (`households.income_account_id`, "Income lands
in" on the budgets page, `GET/PUT /api/settings`) — `/add` switches to it for Money in, unless the
income category names its own account. A goal's target is how much to **add**, not a balance to
reach.

**Goals share accounts by priority.** Every goal has a `priority` (1 first; one order per household,
set with the ↑/↓ buttons, `PUT /api/goals/order`, which keeps the goals in the places they held among
the rest). A linked goal's progress is its share of the account's money, worked out by replaying the
account (`internal/goalfill`, pure, in cents; `ledger.goalFills` loads it):

- Money **added** — a transfer in, or income there other than what the account earned by itself
  (`goalMoney`: not interest, and not dividends, whether posted, confirmed or typed in under the
  Dividends or Interest category — a Roth's dividends aren't contributions) — fills the
  account's open goals in priority order, each up to what is left of its **share of that month** (a
  monthly goal's target; a long-term goal's plan in force, none without one), never past its target.
  What's left then fills the goals up to their targets in the same order — **on the income account
  too**, so a long-term goal kept there fills from paychecks (a monthly goal's target is its share,
  so it takes no more). Only money past every goal's target is free.
- Any other money in — the starting balance, interest, refunds, money from before a goal started —
  is **free**. Trades count neither way (the cash is still in the account as shares).
- Money **leaving** comes out of free money first; only past that does it come off the goals,
  **lowest priority first**. Within a day money in counts before money out, so a paycheck and a bill
  on the same date don't dip into savings.
- A monthly goal closes with its month: what it held then is what it saved, and its money becomes
  free. A reached goal takes no more but keeps what it holds.
- A monthly goal can **count toward** a long-term goal on the same account (`goals.parent_id`,
  "Counts toward" on the monthly goal form; `assertParent`): it is that month's chunk of it. What
  fills the monthly goal fills the long-term goal too — one amount of money on both (the long-term
  goal's `goalfill.Entry.Via` names the monthly goal it came through, and `FilledIn` skips those so
  the account's money isn't counted twice) — and when the month closes the money stays with the
  long-term goal instead of coming free. The chunk replaces the long-term goal's own plan that
  month (`share` is 0, and `savingsLines` drops its line). Spending that drains the shared money
  takes it off both. Without the link they compete: the monthly goal takes its target first and
  only what's left reaches the long-term goal.

Nothing is stored: `goalSelect` leaves `saved` at 0 for linked goals and `withFills` /
`savingsLines` fill it in, so editing or deleting any transaction just replays. Goals come in **two
kinds**. A **long-term** goal counts from `started_on`; its share of each
month's budget is a plan versioned by month in `goal_plans` (`effective_from`, like budgets; a NULL
amount stops it), set with `setGoalPlan`: saving what's already in force writes nothing, and a
change applies "from here on", dropping later rows. A **monthly** goal has `goals.month` set: it
applies to that month only, counts only money added inside it, closes with the month, and its
target is the month's amount. `ListGoals` (the Long-term Goals card and the dashboard) returns
long-term goals only, in priority order; monthly goals are created and edited from the month's
Savings section (`GET /api/goals/{id}` fetches one). A goal can't switch kinds. Each month's Savings
lines (`BudgetMonth.savings`, in priority order, `moved` = that month's change in what the goal
holds; `added` = `moved` plus, on the account's last line, money added to the account that month
past what its lines took — more than planned, or what a plan-less long-term goal soaked up — so the
line shows what was really put in; not on the income account, where that extra is just pay) are the long-term goals whose plan in force has an amount plus the monthly goals for that
month. "Add money" on the line is a real transfer from the income account into the goal's account —
which then fills that account's goals in order, so on a shared account it isn't aimed at one goal —
and is hidden for goals on the income account, which fill from income by themselves. A goal with no
account still takes hand-logged `goal_contributions`.

**Each line opens to what's behind it.** Every income, savings, debt and spending line on the
budgets page has a closed `ActivityDropdown` that fetches on first open and again whenever the month
reloads. A budget's is its category's transactions for the month (`GET /api/transactions` — the
category alone selects what `spent` counted), with the recurring charges still to post listed
first and muted (`Budget.scheduled_items`, which `scheduled` is the sum of); a debt line's is everything on the account but
adjustments. A goal's comes from `GET /api/goals/{id}/activity?month=` (`ledger.GoalActivity`): the
replay records which movement filled or drained each goal (`goalfill.Result.Entries`), so a row
shows the goal's **part** of a transaction ("of +$400.00" when it isn't the whole thing), drains
included, and the rows sum to the line's `moved`. A hand-tracked goal lists its contributions. Each
goal on the Long-term Goals card has the same dropdown for its whole life (`?month=all`,
`ledger.GoalActivityAll`), where the rows sum to what the goal holds.

**Spending from savings.** When more leaves the income account in a month than the income there was
to plan on less the savings planned, the difference was money meant for savings
(`SavingsShortfall`, `ledger/shortfall.go`). Savings transfers themselves aren't spending, and only
transfers *out to* goal accounts are set aside — pulling money back from savings already lowers
that goal's month, so counting it again would double it. For the current month the income to plan
on is the higher of expected and received (rent goes out before the paycheck lands); a past month
uses what was received. The shortfall is capped at what was planned, split across the lines by
monthly amount (`overspent`, the last line taking the rounding), and lowers the month only — the
goal's overall progress still moves only when money moves in or out of its account. Goals kept **on
the income account** take no share: spending that reaches their money already drained them, so
what they lost that month (`goalFill.DrainedIn`) is taken off the shortfall before it's charged to
the goals planned elsewhere.

**Debt payments.** A transfer into a credit card or loan from an account that isn't one is a debt
payment (`debtPaymentGroup` in `ledger/debts.go`; `Transaction.debt_payment` marks both legs, and
the rows read "Debt payment"). It is still a transfer — no kind, balance or total changes. What
counts toward the month is the **paydown**: paid beyond what was newly charged to that account in
the month (purchases net of refunds, interest, fees, money moved off it), never below zero —
purchases on a card already count in their own categories, so paying them off isn't counted twice.
`BudgetMonth.debts` has a line per open card and loan (paid, charged, paydown, owed now) with an
optional planned monthly paydown, versioned by month in `debt_plans` like `goal_plans`
(`PUT /api/debt-plans`; a blank amount stops it). The plan becomes expected income − budgeted
spending − savings − planned paydown = left over. The savings shortfall is unchanged: a card payment
is money that left the income account without going to savings, same as before.

## The Recurring Engine

`internal/recurring` computes occurrence dates by **index from a fixed anchor**, never by adding an
interval to the previous occurrence. That is what makes month-end rules behave: a rule anchored on
the 31st fires Feb 28, then returns to Mar 31 rather than sticking at the 28th. It also means no
accumulated drift. Supports daily, weekly, biweekly, semimonthly, monthly, quarterly, yearly, each
with an interval multiplier.

`internal/scheduler` runs on a ticker (`SCHEDULER_INTERVAL`, default 5m) with an immediate pass on
boot, under a `pg_try_advisory_lock`. It is **idempotent rather than reliable**:

- `recurring_occurrences` has `UNIQUE (rule_id, due_date)` — re-materializing is a no-op
- posting flips `scheduled` → `posted` in the same transaction that writes the ledger rows, guarded
  by the current status, so a lost race rolls back instead of double-posting
- net worth snapshots upsert on `(household_id, snapshot_date)`
- occurrences are only materialized **after the rule's last posted/skipped date**
  (`ledger.LastHandledOccurrence`). The unique key alone is not enough: editing a rule changes its
  dates, and the new schedule's past dates are not in the table yet. Without this boundary, moving a
  monthly charge from the 1st to the 15th back-posted every 15th since `start_date`.

So a tick can run twice, overlap another process, or not run for a week, and the ledger still lands
correct. The last case is real on a single home server: a deploy, a pod restart or `bulbasaur`
rebooting can leave the process down when something comes due, and it has to be picked up on the
next boot's immediate pass. "Today" is computed in the **household's** timezone, not the server's.

## Investment Prices

Prices come from Yahoo Finance's unofficial chart/search endpoints (no key) behind
`quotes.Provider`. `quotes.ErrNotFound` means "no such symbol" (a 400 when logging a trade);
`quotes.ErrUnavailable` is everything else, and callers fall back to stored prices. A symbol is seeded
from its first trade's price, so trades still work when Yahoo is down.

`prices.Refresher` is called by the scheduler (per household, before the net worth snapshot) and by
`GET /api/accounts/{id}/holdings`, which the account page polls every 60s. Staleness is judged from
the DB, so they don't duplicate fetches: stocks/ETFs `QUOTES_MARKET_TTL` (1m) during US market hours,
15m otherwise; mutual funds 15m always (one NAV a day); failed symbols back off 5m. HTTP-triggered
refreshes get a 4–5s budget, well inside the 15s `WriteTimeout`.

**Value history is rebuilt, not snapshotted.** `ledger.ValueHistory` replays cash and trades day by
day (`portfolio.ValueSeries`) against `security_prices`, carrying the last close over weekends and
using `securities.last_price` for today, so its last point equals the holdings view. It needs closes
back to each symbol's first trade, but a quote only brings ~5 days: `prices.Refresher.BackfillHistory`
fills the rest from `Provider.History`, called by the scheduler and by the value-history endpoints
(within budget). `securities.history_from` is the date it was *asked* to cover, so a symbol isn't
re-fetched until a trade is back-dated earlier than that. Sold-out symbols still count toward past values.

`GET /api/investments` combines every non-archived investment account by valuing each one like its own
page and summing the results (not merging shares first), so the totals match the account pages to the
cent. The dashboard's `investments` line uses stored prices only and never calls the provider.

A fund's yield comes from `quoteSummary` (`summaryDetail.yield`), which unlike `chart` needs a
session: a cookie from `fc.yahoo.com` plus a crumb from `/v1/test/getcrumb`, kept in the client's
cookie jar and re-fetched once when Yahoo answers `Invalid Crumb`. `chart` carries no dividend events
for money market funds, so the yield can't be derived from payouts.

Yahoo quirks: the full Chrome User-Agent got 429s while `Mozilla/5.0` didn't; day change is derived
from `regularMarketChangePercent` because a fund's latest NAV is often dated the next morning, and
`chartPreviousClose` is the close before the *range*, not before today.

## Charts and Projections

Every account type except checking, savings and cash gets a history chart and a projection on its
page — every investment and retirement account, trades or not. History comes from
`GET /api/accounts/{id}/value-history`, which serves **any** account named explicitly — one with no
trades replays to its balance alone (a liability's values are negative;
`ValueHistoryCard liability` flips them to "owed"). The unfiltered form still means every
securities-holding account.

Projections are **frontend-only and pure**: `src/lib/projection.ts` (`projectGrowth`,
`projectPayoff`, `monthlyInflow`) with vitest tests. `GrowthProjectionCard` covers investment,
retirement (also combined on `/investments`) and high-yield savings; `PayoffCard` covers credit
cards and loans. Their starting contribution/payment is what the household's recurring rules put
into the account each month (`monthlyInflow`: transfers in + income there). Their starting return
is `expectedReturn`: a high-yield savings account's APY, or for an investment/retirement account
its `cash_yield` (the cash fund's latest yield as an APY, else its latest hand-entered rate) blended
with `MARKET_RETURN` (7%) by how much of it is cash — an all-SPAXX account projects at SPAXX's yield
as a `steady` line with no range, not at a stock-market 7%. `/whatif` starts from the same rate. APR isn't stored on
accounts — it's an assumption like the rest. Assumptions are remembered per device and account
(`recallValues` in `lib/remember.ts`), but only once they differ from the defaults, so untouched
values keep following the recurring rules.

`/whatif` (Wealth menu; "What if…" on an account page links to it with `?account=`) takes any
account, or none, and lets every assumption move — including the balance itself, yearly raises to
contributions (`raise`) and a one-time deposit or withdrawal (`oneTime`) in `projectGrowth`. It keeps
the account as it really is on the chart as "As things are", seeded with **exact** values (not
rounded: cents a month compound into hundreds), so an untouched what-if differs by $0. Cards and
loans get `PayoffCard` with an editable amount owed. Nothing on the page is remembered
(`PayoffCard remember={false}`); its suggested payment follows the amount owed until the user sets one.

Every line chart shares one hover layer, `addCrosshair` in `src/lib/chart.ts`: a snapping
hairline and one tooltip for all series, pointer events for touch, arrow keys when focused. Tooltip
text goes through `textContent`. Series colours are `SERIES` there (validated together for
colour-blind separation); always pair them with a legend.

## Receipts

`POST /api/receipts` takes one multipart `image` (jpeg/png/webp by sniffing, 5 MB cap, read in
memory — never `ParseMultipartForm`, which spills to disk). The browser downscales to 2576px and
re-encodes to JPEG first (`src/lib/image.ts`), which also converts HEIC and strips EXIF/GPS. The
photo is stored as `receipts.image` BYTEA; list queries never select it.

**Reading is done twice-safe, like prices.** The upload starts `Processor.Start` detached from the
request and waits up to 10s from request start (the server's WriteTimeout is 15s): 201 if the
receipt finished, 202 if not. The scheduler's `processReceipts` finishes the rest. Both go through
`ledger.ClaimReceipt` — one `UPDATE ... pending -> processing` with a 3-minute lease and a
`claim_seq` bump — and every write that ends a claim matches on that `claim_seq`. So only one caller
pays for a model call per claim, a worker whose lease was taken over rolls back
(`ledger.ErrLostClaim`), and the transaction insert and the `posted` flip share one database
transaction. A cancelled context hands the claim back uncounted; a real failure backs off
2/4/8/16 min and goes to review after 5.

**Statuses:** `pending`, `processing`, `needs_review`, `posted` — no `failed`; an unreadable
receipt needs the same thing from the user as a doubtful one. `CHECK ((status='posted') =
(transaction_id IS NOT NULL))`, and `transaction_id` is `ON DELETE CASCADE`: deleting the
transaction deletes the photo, and `DELETE /api/receipts/{id}` refuses a posted one. Once posted,
the transaction is what counts: the Receipts page's Posted list is `GET /api/transactions?receipt=true`
(not the receipt's extracted fields), and each row opens `TransactionModal.svelte` — the same
income/expense/refund form Activity uses — so a posted receipt can be corrected or deleted there.

**It posts by itself only when `receipts.Decide` finds nothing to hold for:** total and date read,
date within 60 days and not in the future, USD, a purchase not a return, subtotal+tax+tip matching
the total, the suggested category matching one of the household's non-archived expense categories
exactly (case-insensitive), and exactly one account — card last-4 against any of the cards in `accounts.mask` (a list, "1234, 5678" — one debit card per person; `models.CardDigits`), or
tender cash with exactly one `cash` account. **A category that names an account
(`categories.default_account_id`, "Always goes on" on the Categories page) wins over both**: gas
goes on the Visa whatever card the receipt shows. Receipts uploaded by the iPhone Shortcut
(`receipts.via_shortcut`) skip that and match the ordinary way — the processor blanks the category
accounts before `Decide`, and the review form doesn't follow them either. Then the processor holds it anyway if an expense of
the same amount is already on that account within a day (`possible_duplicate`: the ledger is kept
by hand, so a receipt is often photographed after being typed in). Reason codes are in
`models.Reason*`; the frontend words them in `src/lib/receipts.ts`.

**Model output is untrusted.** Claude gets the photo, today's date and expense category *names* —
nothing about accounts. The schema (`output_config.format`, a byte-stable const in
`vision/anthropic.go`) constrains shape only; `Decide` cleans and bounds every string and matches
every id against the household's own lists. Categories are never put in the schema as an enum.

## The Assistant (Ask)

`/chat` (**Ask** in the top bar, first under More on phones) is a conversation with Claude about the
household's money. It is **read-only by design**: the model gets nine tools in
`internal/assistant/tools.go` (accounts, categories, transaction search, `spending_breakdown`,
budget month, goals, recurring, investments, net worth history), each a thin wrapper over a ledger
method the pages already use, so its numbers are the pages' numbers. `ledger.SpendingBreakdown`
is the one query added for it: totals grouped by category/merchant/month/week/account, with the
same kind rules as the dashboard (refunds net against spending; transfers and trades never count).
Tool results over 80 KB are refused with a "narrow it" hint rather than truncated — a cut-off
list would be summed as if complete.

- **Transport.** Raw HTTP like `vision`, but **streamed** (`assistant/anthropic.go` rebuilds each
  content block from SSE deltas). `POST /api/chats/{id}/messages` answers as server-sent events
  (`text`, `tool`, `done`, `error`) and lifts the 15s `WriteTimeout` for that response through
  `http.ResponseController` — which is why `middleware.statusWriter` has `Unwrap`; without it the
  stream dies mid-answer (`handlers/chat_test.go` guards this). A `: ping` comment every 15s and
  `X-Accel-Buffering: no` keep the nginx in front from buffering or idling it out.
- **Storage.** `chats.messages` is the Messages API transcript **verbatim** — thinking blocks
  (with signatures), tool calls and tool results — replayed as-is each turn and only ever appended
  to. A turn is saved only once it finishes, guarded by the transcript length it was built on
  (`ErrChatChanged` if two devices answer the same chat at once); a failed turn saves nothing and
  the app puts the question back in the box. What the app shows is derived on read
  (`assistant.Display`). Chats with no messages (first question failed) aren't listed.
- **Request.** `CHAT_MODEL` (default `claude-opus-5`), adaptive thinking at effort `medium`,
  `fallbacks: "default"` (after a mid-answer fallback, `replayable` drops the declined model's
  thinking/tool blocks before the `fallback` marker, as the API requires), top-level
  `cache_control` so the fixed system prompt + tools + history are cached across rounds. The
  system prompt and tool list are **constants** — anything that varies (today's date, in the
  household's timezone) goes in the user turn as its own text block, so the cache holds.
- **Rendering.** `src/lib/markdown.ts` is a small escape-first renderer (paragraphs, lists, tables,
  bold/italic/code; no links or images). Model text can quote what the family typed, so never feed
  it to `{@html}` any other way.
- **What Claude knows** (the button on `/chat`, `AssistantContextModal.svelte`) is the family's
  own context, like a claude.ai Project — which the API can't reach, so it lives here:
  instructions (`households.assistant_instructions`) and attached files (`assistant_files`: PDF or
  UTF-8 text, 10 MB each, 20 MB together, bytes in the DB). Instructions go in a **second system
  block** after the constant prompt; files go as `document` blocks in front of the chat's first
  question **on every request but are never stored** in the transcript, the last one carrying a
  cache breakpoint so new chats reuse it. A chat with neither sends the plain-string system prompt
  as before. Each chat **snapshots** them on its first question (`chats.context`, set by
  `AppendChat`, never replaced): editing them changes new chats only, because changing what
  precedes the history would invalidate the thinking blocks replayed after it. So a removed file
  is only marked `removed_at` while a chat still names it, and deleted with the last such chat
  (`purgeRemovedFiles`).
- **Usage is recorded, never shown.** Every Messages API request a turn makes (one per tool round)
  writes an `assistant_usage` row: model, round, stop reason, the four token counts and the raw usage
  object (fallback `iterations` included). `readStream` overlays `message_delta`'s cumulative usage on
  `message_start`'s; `Reply` emits it as a `usage` event even when the request then fails (a refusal
  or a dropped stream was still billed) and the chat handler stores it with a non-cancellable
  context. Rows keep their cost when the chat is deleted (`chat_id` → NULL). Find a big one with
  `SELECT * FROM assistant_usage ORDER BY input_tokens + cache_creation_input_tokens + output_tokens DESC`.
- Enabled whenever `ANTHROPIC_API_KEY` is set (independent of `RECEIPTS_PROVIDER`); otherwise
  `GET /api/chats` reports `enabled: false` and the page says so.

## Migrations

`internal/database/migrations/NNN_snake_case.{up,down}.sql`, embedded and applied at every boot.
`001`–`005` are the bank-sync era, kept as history. **`006_family_ledger` is the base schema** —
it drops everything from before and creates households, accounts, categories, transactions,
recurring_rules, recurring_occurrences, budgets, goals, goal_contributions, net_worth_snapshots.
`007_investments` adds securities, security_prices, trades, and the `trade` transaction kind.
`008_refunds` adds the `refund` kind (positive, expense category required).
`009_receipts` adds the `receipts` table and the `receipt` transaction source.
`010_device_keys` adds `device_keys`, the per-phone keys the iPhone Shortcut uses.
`011_retirement_accounts` adds the `retirement` account type and `accounts.tax_treatment`.
`012_high_yield_savings` adds the `high_yield_savings` type, `savings_rates`, `interest_postings` and
the `interest` transaction source.
`013_cash_fund_yields` adds `accounts.cash_fund` / `cash_fund_since` and `security_yields`.
`014_category_accounts` adds `categories.default_account_id` and `receipts.via_shortcut`.
`015_savings_plan` adds `households.income_account_id` and `goals.started_on` / `monthly_amount`
(existing goals start from their creation date).
`016_goal_kinds` adds `goals.month` (monthly goals) and `goal_plans` (long-term monthly shares by
month), replacing `goals.monthly_amount`: a goal whose monthly amount equalled its target became a
monthly goal for the month after it was created; any other became a plan starting that month.
`017_chats` adds `chats` (the assistant's conversations; `messages` is the raw API transcript).
`018_adjustments` adds the `adjustment` transaction kind (a dropped balance; any sign, no category).
`019_goal_priority` adds `goals.priority` (existing goals numbered in the order the list showed them,
monthly goals after).
`020_debt_plans` adds `debt_plans` (a card or loan's planned monthly paydown, by month).
`021_dividends` adds `security_dividends`, `dividends`, `securities.dividends_checked_at` and the
`dividend` transaction source.
`022_splits_and_pay_dates` adds `security_splits`, `splits` and `security_dividends.pay_date`.
`023_income_plans` adds `income_plans` (one expected monthly income for the household), converting
each month's income-category budgets into their sum and deleting them.
`024_assistant_context` adds `households.assistant_instructions`, `assistant_files` and
`chats.context` (what Ask knows beyond the ledger, snapshotted per chat).
`025_goal_parents` adds `goals.parent_id` (a monthly goal counting toward a long-term goal).
`026_assistant_usage` adds `assistant_usage` (tokens billed per Ask API request, recorded not shown).

## Conventions

- **Errors:** `ledger.ErrNotFound` → 404, `ledger.ErrInvalid` → 400 with its message passed through
  to the user, anything else → logged in full, 500 with a generic message. All via `handlers.fail`.
- **Ownership:** foreign keys do not know about tenancy, so `assertAccount` / `assertCategory` check
  household scope before any write that references them.
- **JSON:** request decoding uses `DisallowUnknownFields` so a typo'd field name fails loudly.
- **Dates:** `YYYY-MM-DD` everywhere, on the wire and in the DB. `lib/pq` returns `time.Time` for
  DATE columns, so reads go through `ledger.dateStr`.
- **Frontend:** shared formatters in `src/lib/format.ts`, design tokens as CSS custom properties in
  `+layout.svelte`, form primitives in `src/lib/components/{Field,Button,Modal}.svelte`. Use them
  rather than re-declaring `Intl.NumberFormat` or hex colours per page.
- **Phone first.** The app is used mostly on phones and is installable (`static/manifest.webmanifest`,
  `static/icons/`). From 900px up, the top bar groups pages into Money / Plan / Wealth menus
  beside Dashboard, with a **+ Add** menu (log, scan a receipt, transfer) and the Settings gear —
  `GROUPS` in `+layout.svelte`. Below 900px it swaps to a bottom tab bar (Home, Activity, **+**,
  Budgets, More) and `Modal` becomes a bottom sheet. Below 640px table-like lists stack: give
  a desktop column-header row the `table-head` class, put rows in a `.table-scroll`, and group dated
  rows under `.day-heading` with `groupByDate` / `formatDayHeading`. Paired fields go in a
  `.form-row`, which wraps on narrow screens. Money inputs carry `inputmode="decimal"`.
- **Accounts group by type or institution**, chosen per device (`lib/grouping.svelte.ts`,
  localStorage). `groupAccounts` in `lib/grouping.ts` is the one grouping — institutions merge
  case- and whitespace-insensitively, and the backend trims `institution_name` too. The
  `GroupBySwitch` appears only where accounts are listed (`/accounts`, the dashboard); every account
  `<select>` renders `<AccountOptions {accounts} />` and follows the same choice with `<optgroup>`s.
- **Logging is one screen.** `/add` is where the home-screen icon opens (`start_url`) and where the
  tab bar's **+** goes: amount, category chips sorted by recent use, Save, Undo. It fills in the
  description from the category, switches to the category's account when it names one (and back
  when it's unpicked; a routed account isn't remembered), starts on this device's default account
  — the one pinned in Settings, else the last one used (`startingAccount` in `lib/remember.ts`,
  localStorage; the Activity form and Shortcut setup use it too) — scans
  receipts, and takes a prefill from `?amount=&kind=&category=&note=`. `/transfers?new`
  opens the transfer form. Android long-press shortcuts are in the manifest.
- **A receipt is one tap from anywhere.** The top bar's camera button (every page, phone and
  desktop) and `/add`'s "Snap a receipt" both call `openCamera()` from `lib/capture.svelte.ts`,
  which the Receipts page also calls with its own handler. On a phone it opens `CameraSheet` —
  the app's own camera (`getUserMedia` viewfinder, shutter, **Photos** button), because the
  phone's camera that `<input capture>` opens has no way into the camera roll, and receipts are
  often screenshots. Photos and every fallback go through the layout's two hidden file inputs:
  one with `capture="environment"` (used when the live camera can't start) and one without (the
  camera roll; on desktop the plain file picker). Everything lands in `takeFile`. A file input
  only opens from the tap's own handler — browsers require a direct user gesture.
- **Service worker** (`src/service-worker.ts`) caches the build output and icons so the installed
  app launches without the network. Page loads are network-first with the cached page as an
  offline fallback; `/api/` is never cached. The manifest, `/icons/` and `/service-worker.js` are
  exempt from auth — they're fetched without a session, and a redirected service worker script
  fails to register.
- **Health check:** `GET /health` must return 200.
- **Env vars:** `PORT`, `DB_HOST`, `DB_PORT`, `DB_NAME`, `DB_USER`, `DB_PASSWORD`, `DB_SSLMODE`,
  `APP_PASSWORD`, `SCHEDULER_INTERVAL`, `SCHEDULER_HORIZON_DAYS`, `QUOTES_PROVIDER` (`yahoo` default,
  or `none`), `QUOTES_MARKET_TTL`, `RECEIPTS_PROVIDER` (`none` default, or `anthropic`),
  `ANTHROPIC_API_KEY` (required with `anthropic`), `ANTHROPIC_WORKSPACE_ID` (`wrkspc_…`, sent as
  `anthropic-workspace-id`; needed only when the key isn't scoped to one workspace — the API 400s
  without it), `RECEIPTS_MODEL` (default `claude-opus-5`), `CHAT_MODEL` (default `claude-opus-5`;
  the assistant is on whenever `ANTHROPIC_API_KEY` is set)

## Auth

Still a **single shared password** (`APP_PASSWORD`) with an HMAC cookie. The cookie lasts 90 days
and `GET /api/auth/status` — called on every page — re-issues it, so a phone in use is never logged
out. Note what it is not: the cookie value is a constant, identical for every login forever, with no
server-side revocation; a lost phone stays signed in until `APP_PASSWORD` changes. If
`APP_PASSWORD` is unset, auth is disabled entirely.

**The iPhone Shortcut uses device keys instead** (`/shortcut` page, `ledger/devicekeys.go`,
`handlers/shortcut.go`). Setup (`/shortcut`) is offered only on iPhone/iPad (`lib/device.ts` —
iPadOS reports itself as a Mac, so a touch-screen "Mac" counts); everywhere else it's out of the
nav and the page just points to Settings. `/settings` (the gear on desktop, More on phones) lists
and revokes phones and holds Sign out. A Shortcut can't carry the cookie, so each phone gets its own `fgn_…` key,
sent as `Authorization: Bearer`. Only its SHA-256 is stored; it's shown once and revoked by
deleting the row. A key reaches exactly three endpoints — `GET /api/shortcut/categories` (names, most
used first), `POST /api/shortcut/log` (`amount`, `category` by name, optional `note`/`refund`),
which logs to the key's own account dated the household's today, and `POST /api/shortcut/receipt`
(the raw JPEG as the body), which goes through the same `ReceiptHandler.ingest` as an app upload. The cookie middleware exempts
`/api/shortcut/`, and the handler requires a key even when `APP_PASSWORD` is unset. The Shortcut
endpoints answer in plain text, errors included, because iOS shows the body as a notification.

Real accounts — email/password users, email invites, and passkey-or-PIN device unlock — are planned
but not built. The schema is already shaped for it.

## Gotchas

- **The production image has no zoneinfo.** `cmd/server/main.go` imports `time/tzdata`; without it
  `LoadLocation` fails in the alpine container and both the household's "today" and US market hours
  silently fall back to UTC.
- **Tests that touch `securities` must use their own symbols** (e.g. suffix the household id).
  That table is global, and DB tests run concurrently against one database.

- **`frontend/build` must exist before `go build`.** `frontend.go` embeds it with
  `//go:embed all:frontend/build`, so a stale or missing build silently ships the wrong UI.
- **Quote values in the Postgres DSN.** `lib/pq` skips whitespace after `=`, so an unquoted empty
  value swallows the next token — `password= dbname=fangorn` parses as `password="dbname=fangorn"`
  with no dbname, and libpq then connects to a database named after the user. `Config.DSN` quotes
  and escapes every value; `internal/config/config_test.go` guards it.
- **`Dockerfile` must match `go.mod`'s Go version.** They drifted once (1.22 vs 1.26) and the image
  build failed.
- **Node is 22 everywhere** — local dev, the `Dockerfile`'s frontend stage and `deploy.yml`.
  `vitest` 5 needs Node ≥ 22.12 and `frontend/.npmrc` sets `engine-strict=true`, so an older Node
  fails `npm ci` outright. The first deploy failed on exactly this (CI was on 20); a cached
  `npm ci` layer hid it from a local `docker build`, so rebuild with `--no-cache` after bumping.
- **An httptest handler must read a POST body before waiting on `r.Context().Done()`.** The server
  only notices the client hanging up once the body is consumed; the vision timeout test hung on it.
- **GHCR images are public.** `.dockerignore` excludes `.env*`, `teller/`, `client_secret*.json`,
  `*.pem`, `*.key` — `Dockerfile` does `COPY . .`, and the GHA cache exports intermediate layers.

## Deployment

fangorn runs on the k3s cluster (`bulbasaur`) at `fangorn.cwnel.com`, following the
`~/Dev/portfolio/detailing` pattern. Its AWS infrastructure was torn down entirely — there is no
ECS service, RDS database or Pulumi stack.

- **`.github/workflows/deploy.yml`** — every push to `main`: frontend check/test/build, `go vet`,
  `go test` (DB tests against a Postgres service container), then build → GHCR
  (`ghcr.io/cwnelson215/fangorn`, public) → Tailscale → write `app-secrets` → `kubectl apply -k
  k8s/overlays/prod` → wait for rollout. PRs run the tests only.
- **`k8s/base` + `k8s/overlays/prod`** — Deployment (1 replica, read-only root FS, UID 1001, which
  the `Dockerfile` pins to match), Service, Traefik Ingress, cert-manager `Certificate`
  (`letsencrypt-prod`). Readiness is `/ready`, liveness `/health`. Plain env
  `RECEIPTS_PROVIDER=anthropic`, `DB_SSLMODE=require`.
- **Provisioned once by hand (2026-09-24):** the `fangorn` namespace, the `github-deployer`
  RoleBinding (also in `bulbasaur-infra/ci/github-deployer.yaml`), and a `fangorn` role owning a
  `fangorn` database in `Cluster/platform-pg`, with `db-creds` (`host`, `port`, `database`,
  `username`, `password`) in the `fangorn` namespace. CI never touches these.
- **GitHub repo secrets:** `KUBECONFIG`, `TS_AUTHKEY` (same values as the other apps),
  `APP_PASSWORD`, `ANTHROPIC_API_KEY`, and optionally `ANTHROPIC_WORKSPACE_ID`. The workflow refuses to deploy if either of the last two is
  empty — an unset `APP_PASSWORD` would switch login off on the public internet.
- A change to `app-secrets` alone doesn't restart the pod; run
  `kubectl rollout restart deployment/fangorn -n fangorn`.

`index.ts`, `Pulumi.yaml`, `Pulumi.dev.yaml` and the root `package.json`/`tsconfig.json` are
leftovers from the torn-down AWS deployment. Nothing uses them and they point at resources that no
longer exist; don't extend them.
