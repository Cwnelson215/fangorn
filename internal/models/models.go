// Package models holds the shared domain types for the family ledger.
//
// Sign convention, used everywhere:
//
//	Transaction.Amount is signed RELATIVE TO THE ACCOUNT.
//	positive = money in, negative = money out.
//
// Liability accounts (credit_card, loan) therefore carry negative balances, which
// makes balance = StartingBalance + sum(Amount) and netWorth = sum(balance) correct
// for every account type without special-casing.
package models

import (
	"encoding/json"
	"strings"
	"time"
)

// Account types and the class each implies.
const (
	AccountChecking = "checking"
	AccountSavings  = "savings"
	// AccountHighYieldSavings is a savings account that earns interest by
	// itself: it keeps a rate history and the scheduler posts each month's
	// interest (internal/interest).
	AccountHighYieldSavings = "high_yield_savings"
	AccountCash             = "cash"
	AccountInvestment       = "investment"
	AccountRetirement       = "retirement"
	AccountCreditCard       = "credit_card"
	AccountLoan             = "loan"

	ClassAsset     = "asset"
	ClassLiability = "liability"
)

// Tax treatments of a retirement account. Every retirement account has one;
// no other type does.
const (
	TaxRoth        = "roth"        // contributed after tax, withdrawn tax-free
	TaxTraditional = "traditional" // contributed pre-tax, taxed on withdrawal
)

// EarnsOnCash reports whether an account of this type can keep a rate history
// and have the scheduler post what its cash earns each month. A high-yield
// savings account earns interest on its whole balance; an account that holds
// securities earns on its uninvested cash, which sits in a money market fund
// such as Fidelity's SPAXX and pays a monthly dividend.
func EarnsOnCash(accountType string) bool {
	return accountType == AccountHighYieldSavings || HoldsSecurities(accountType)
}

// HoldsSecurities reports whether an account of this type keeps a trade log and
// holdings. A retirement account is an investment account with rules on top, so
// everything that works for one — trades, prices, value history, the
// investments summary — asks this rather than comparing against a single type.
func HoldsSecurities(accountType string) bool {
	return accountType == AccountInvestment || accountType == AccountRetirement
}

// Transaction and rule kinds.
const (
	KindIncome   = "income"
	KindExpense  = "expense"
	KindTransfer = "transfer"
	// KindTrade is the cash side of a buy or sell in an investment account. It is
	// only ever written by the trade endpoints, and like a transfer it is neither
	// income nor spending.
	KindTrade = "trade"
	// KindRefund is money coming back from a category that was already spent in —
	// a return, a reimbursement, a reversed charge. It is positive like income but
	// counts as negative spending, so it reduces that category's totals instead of
	// raising what the household earned. It always carries an expense category.
	KindRefund = "refund"
	// KindAdjustment takes money off (or puts it back on) an account's books
	// without earning, spending or moving it — dropping what's left in an account
	// being closed. It changes the balance and net worth only, never a total.
	KindAdjustment = "adjustment"
)

// CategoryKindFor reports which category kind a transaction of this kind must
// use, or "" when the kind does not constrain the category at all (transfers and
// trade legs are not categorized spending).
//
// A refund takes the same side as the expense it is cancelling, because it
// points at the category the money is coming back from.
func CategoryKindFor(txnKind string) string {
	switch txnKind {
	case KindIncome:
		return KindIncome
	case KindExpense, KindRefund:
		return KindExpense
	}
	return ""
}

// Recurrence frequencies.
const (
	FreqDaily       = "daily"
	FreqWeekly      = "weekly"
	FreqBiweekly    = "biweekly"
	FreqSemimonthly = "semimonthly"
	FreqMonthly     = "monthly"
	FreqQuarterly   = "quarterly"
	FreqYearly      = "yearly"
)

// Occurrence statuses.
const (
	OccurrenceScheduled = "scheduled"
	OccurrencePosted    = "posted"
	OccurrenceSkipped   = "skipped"
)

// Transaction sources.
const (
	SourceManual    = "manual"
	SourceRecurring = "recurring"
	// SourceReceipt is a transaction posted from a photographed receipt.
	SourceReceipt = "receipt"
	// SourceInterest is a high-yield savings account's monthly interest.
	SourceInterest = "interest"
	// SourceDividend is a stock or fund dividend the app found and someone
	// confirmed.
	SourceDividend = "dividend"
)

// SavingsRate is one entry in a high-yield savings account's rate history: an
// APY in percent, in effect from a date until the next entry.
type SavingsRate struct {
	ID            int     `json:"id"`
	AccountID     int     `json:"account_id"`
	APY           float64 `json:"apy"`
	EffectiveFrom string  `json:"effective_from"`
}

// ClassForType returns the balance class implied by an account type.
// Unknown types are treated as assets; the DB CHECK constraint is the real guard.
func ClassForType(accountType string) string {
	switch accountType {
	case AccountCreditCard, AccountLoan:
		return ClassLiability
	default:
		return ClassAsset
	}
}

// SplitCards splits an account's mask into its parts. An account can list
// several cards — one debit card per person on a checking account — stored as
// "1234, 5678"; commas, semicolons, slashes and spaces all separate.
func SplitCards(mask string) []string {
	return strings.FieldsFunc(mask, func(r rune) bool {
		return r == ',' || r == ';' || r == '/' || r == ' ' || r == '\t'
	})
}

// IsCardDigits reports whether s is the last 4 digits of a card.
func IsCardDigits(s string) bool {
	return len(s) == 4 && strings.Trim(s, "0123456789") == ""
}

// CardDigits is the last-4 digits of each card on an account. Anything that
// isn't four digits is left out, so an old free-form mask simply matches
// nothing.
func CardDigits(mask string) []string {
	var out []string
	for _, part := range SplitCards(mask) {
		if IsCardDigits(part) {
			out = append(out, part)
		}
	}
	return out
}

// ValidAccountType reports whether t is one of the supported account types.
func ValidAccountType(t string) bool {
	switch t {
	case AccountChecking, AccountSavings, AccountHighYieldSavings, AccountCash,
		AccountInvestment, AccountRetirement, AccountCreditCard, AccountLoan:
		return true
	}
	return false
}

type Account struct {
	ID              int     `json:"id"`
	HouseholdID     int     `json:"household_id"`
	Name            string  `json:"name"`
	InstitutionName *string `json:"institution_name"`
	Type            string  `json:"type"`
	Class           string  `json:"class"`
	// Mask is the last 4 digits of each card on the account, "1234, 5678";
	// receipts match a card against any of them (CardDigits).
	Mask                *string `json:"mask"`
	StartingBalance     float64 `json:"starting_balance"`
	StartingBalanceDate string  `json:"starting_balance_date"`
	Currency            string  `json:"currency"`
	Color               *string `json:"color"`
	Notes               *string `json:"notes"`
	// TaxTreatment is TaxRoth or TaxTraditional on a retirement account, nil on
	// every other type.
	TaxTreatment *string `json:"tax_treatment"`
	// APY is a high-yield savings account's current rate in percent (4.35 means
	// 4.35%), nil on every other type and before a rate is set.
	APY *float64 `json:"apy"`
	// CashYield is what the account's cash earns now, as an APY in percent: its
	// cash fund's latest yield when it names one, else its latest hand-entered
	// rate (a high-yield savings account's APY). Nil when its cash earns nothing
	// known. Projections blend it with a market return by how much is cash.
	CashYield *float64 `json:"cash_yield"`
	// CashFund is the money market fund an investment or retirement account's
	// uninvested cash sits in (SPAXX at Fidelity); its yield is looked up and
	// pays the account's monthly cash dividend. Nil on every other type.
	CashFund *string `json:"cash_fund"`
	Archived bool    `json:"archived"`

	// CashBalance is StartingBalance plus every posted transaction on the account.
	// HoldingsValue is the market value of the positions in an account that
	// HoldsSecurities, at the latest known prices (0 for every other type). Balance is their sum, and
	// is the figure net worth adds up. All three are computed on read.
	CashBalance   float64 `json:"cash_balance"`
	HoldingsValue float64 `json:"holdings_value"`
	Balance       float64 `json:"balance"`
}

type Category struct {
	ID       int     `json:"id"`
	Name     string  `json:"name"`
	Kind     string  `json:"kind"`
	Color    *string `json:"color"`
	ParentID *int    `json:"parent_id"`
	// DefaultAccountID is the account this category's spending goes on. A
	// receipt filed under it posts there whatever card it shows, and /add
	// switches to it; the iPhone Shortcut ignores it.
	DefaultAccountID *int `json:"default_account_id"`
	Archived         bool `json:"archived"`
}

type Transaction struct {
	ID              int     `json:"id"`
	AccountID       int     `json:"account_id"`
	AccountName     string  `json:"account_name,omitempty"`
	Date            string  `json:"date"`
	Amount          float64 `json:"amount"`
	Kind            string  `json:"kind"`
	Description     string  `json:"description"`
	Merchant        *string `json:"merchant"`
	CategoryID      *int    `json:"category_id"`
	CategoryName    *string `json:"category_name,omitempty"`
	Notes           *string `json:"notes"`
	TransferGroupID *string `json:"transfer_group_id"`
	RecurringRuleID *int    `json:"recurring_rule_id"`
	TradeID         *int    `json:"trade_id"`
	Source          string  `json:"source"`
	CreatedAt       string  `json:"created_at"`
	// ReceiptID is the photographed receipt this transaction was posted from.
	ReceiptID *int `json:"receipt_id"`

	// DebtPayment marks either leg of a transfer that pays a credit card or
	// loan from an account that isn't one.
	DebtPayment bool `json:"debt_payment"`

	// RunningBalance is only populated by the per-account register view.
	RunningBalance *float64 `json:"running_balance,omitempty"`
}

// Receipt statuses. See migration 009 for what each one means.
const (
	ReceiptPending     = "pending"
	ReceiptProcessing  = "processing"
	ReceiptNeedsReview = "needs_review"
	ReceiptPosted      = "posted"
)

// Reasons a receipt is held for review instead of posting itself. The frontend
// turns each into a sentence, so these are part of the API.
const (
	ReasonMissingTotal       = "missing_total"
	ReasonMissingDate        = "missing_date"
	ReasonNoCategoryMatch    = "no_category_match"
	ReasonAccountUnresolved  = "account_unresolved"
	ReasonNotAReceipt        = "not_a_receipt"
	ReasonLooksLikeReturn    = "looks_like_return"
	ReasonNonUSD             = "non_usd"
	ReasonPossibleDuplicate  = "possible_duplicate"
	ReasonDateOutOfRange     = "date_out_of_range"
	ReasonTotalsDisagree     = "totals_disagree"
	ReasonUnreadable         = "unreadable"
	ReasonExtractionDisabled = "extraction_disabled"
	ReasonExtractionFailed   = "extraction_failed"
)

// Receipt is a photographed receipt and what was read from it. The image itself
// is never part of this — it is served on its own endpoint.
type Receipt struct {
	ID            int      `json:"id"`
	Status        string   `json:"status"`
	ReviewReasons []string `json:"review_reasons"`
	MediaType     string   `json:"media_type"`
	ByteSize      int      `json:"byte_size"`

	Merchant          *string         `json:"merchant"`
	PurchasedOn       *string         `json:"purchased_on"`
	Currency          *string         `json:"currency"`
	TxnType           *string         `json:"txn_type"`
	Subtotal          *float64        `json:"subtotal"`
	Tax               *float64        `json:"tax"`
	Tip               *float64        `json:"tip"`
	Total             *float64        `json:"total"`
	Tender            *string         `json:"tender"`
	CardLast4         *string         `json:"card_last4"`
	CategorySuggested *string         `json:"category_suggested"`
	LineItems         json.RawMessage `json:"line_items"`
	Model             *string         `json:"model"`

	AccountID     *int    `json:"account_id"`
	CategoryID    *int    `json:"category_id"`
	TransactionID *int    `json:"transaction_id"`
	ExtractError  *string `json:"extract_error"`
	CreatedAt     string  `json:"created_at"`
	// ViaShortcut: uploaded by the iPhone Shortcut, so category accounts don't
	// apply to it.
	ViaShortcut bool `json:"via_shortcut"`
}

// Transfer is the paired view of two transactions sharing a transfer_group_id.
type Transfer struct {
	GroupID       string  `json:"group_id"`
	FromAccountID int     `json:"from_account_id"`
	FromAccount   string  `json:"from_account"`
	ToAccountID   int     `json:"to_account_id"`
	ToAccount     string  `json:"to_account"`
	Amount        float64 `json:"amount"`
	Date          string  `json:"date"`
	// CompletionDate is when the money lands in ToAccount, when that is later
	// than Date; InTransit says it hasn't yet.
	CompletionDate *string `json:"completion_date"`
	InTransit      bool    `json:"in_transit"`
	Description    string  `json:"description"`
	Notes          *string `json:"notes"`
}

type RecurringRule struct {
	ID               int     `json:"id"`
	HouseholdID      int     `json:"household_id"`
	Name             string  `json:"name"`
	Vendor           *string `json:"vendor"`
	Kind             string  `json:"kind"`
	AccountID        int     `json:"account_id"`
	AccountName      string  `json:"account_name,omitempty"`
	ToAccountID      *int    `json:"to_account_id"`
	ToAccountName    *string `json:"to_account_name,omitempty"`
	CategoryID       *int    `json:"category_id"`
	CategoryName     *string `json:"category_name,omitempty"`
	Amount           float64 `json:"amount"`
	Frequency        string  `json:"frequency"`
	IntervalCount    int     `json:"interval_count"`
	DayOfMonth       *int    `json:"day_of_month"`
	SecondDayOfMonth *int    `json:"second_day_of_month"`
	DayOfWeek        *int    `json:"day_of_week"`
	MonthOfYear      *int    `json:"month_of_year"`
	StartDate        string  `json:"start_date"`
	EndDate          *string `json:"end_date"`
	NextDueDate      *string `json:"next_due_date"`
	AutoPost         bool    `json:"auto_post"`
	ReminderLeadDays *int    `json:"reminder_lead_days"`
	Paused           bool    `json:"paused"`
	Notes            *string `json:"notes"`
}

type Occurrence struct {
	ID            int     `json:"id"`
	RuleID        int     `json:"rule_id"`
	RuleName      string  `json:"rule_name,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	Amount        float64 `json:"amount,omitempty"`
	AccountName   string  `json:"account_name,omitempty"`
	ToAccountName *string `json:"to_account_name,omitempty"`
	DueDate       string  `json:"due_date"`
	Status        string  `json:"status"`
	TransactionID *int    `json:"transaction_id"`
}

// Budget is a monthly amount planned for a category. On an expense category
// it's a spending limit; on an income category it's the income expected.
type Budget struct {
	ID            int     `json:"id"`
	CategoryID    int     `json:"category_id"`
	CategoryName  string  `json:"category_name,omitempty"`
	CategoryColor *string `json:"category_color,omitempty"`
	// Kind is the category's kind; always "expense" — expected income is BudgetMonth.Income.
	Kind          string  `json:"kind"`
	Period        string  `json:"period"`
	Amount        float64 `json:"amount"`
	EffectiveFrom string  `json:"effective_from"`

	// Spent is the month-to-date spend net of refunds, as a positive number.
	Spent float64 `json:"spent"`

	// Scheduled is recurring expenses in this category that fall in the month
	// but have not posted yet, as a positive number. Always 0 for past months.
	Scheduled float64 `json:"scheduled"`
	// ScheduledItems is what Scheduled is the sum of, soonest first.
	ScheduledItems []ScheduledItem `json:"scheduled_items"`
}

// ScheduledItem is one occurrence of a recurring rule that falls in a budget's
// month and hasn't posted yet. Amount is a positive magnitude, like the rule's.
type ScheduledItem struct {
	RuleID      int     `json:"rule_id"`
	Name        string  `json:"name"`
	Vendor      *string `json:"vendor"`
	Date        string  `json:"date"`
	Amount      float64 `json:"amount"`
	AccountName string  `json:"account_name,omitempty"`
	// AutoPost is false for a rule that waits to be logged by hand.
	AutoPost bool `json:"auto_post"`
}

// BudgetMonth is one month of budgets as the budgets page shows it.
type BudgetMonth struct {
	Month   string   `json:"month"` // first of the month, YYYY-MM-DD
	Budgets []Budget `json:"budgets"`

	// UnbudgetedSpent is the month's expense spend in categories with no budget,
	// including uncategorized transactions, as a positive number.
	UnbudgetedSpent float64 `json:"unbudgeted_spent"`

	// Income is the month's expected income against all income received,
	// whatever its category.
	Income IncomeLine `json:"income"`

	// Savings is each open goal with a monthly amount: planned vs put toward it.
	Savings []SavingsLine `json:"savings"`
	// SavingsShortfall is how much of the month's planned savings was spent
	// from the income account instead, split across Savings by monthly amount.
	SavingsShortfall float64 `json:"savings_shortfall"`

	// Debts is every credit card and loan: what was paid to it in the month and
	// how much of that counts toward the budget.
	Debts []DebtLine `json:"debts"`
}

// IncomeLine is a month's income: one expected amount for the household, and
// every income transaction counted against it regardless of category.
type IncomeLine struct {
	// Expected is the plan in force for the month (income_plans); 0 for none.
	Expected float64 `json:"expected"`
	// Received is all income in the month, uncategorized included.
	Received float64 `json:"received"`
	// Scheduled is recurring income in the month not posted yet; 0 for past months.
	Scheduled float64 `json:"scheduled"`
	// ScheduledItems is what Scheduled is the sum of, soonest first.
	ScheduledItems []ScheduledItem `json:"scheduled_items"`
}

// DebtLine is one credit card or loan in a month's budget.
type DebtLine struct {
	AccountID   int    `json:"account_id"`
	AccountName string `json:"account_name"`
	AccountType string `json:"account_type"`
	// Monthly is the paydown planned for the month, 0 when none is.
	Monthly float64 `json:"monthly_amount"`
	// Paid is what was transferred in from accounts that aren't debts.
	Paid float64 `json:"paid"`
	// Charged is what the month added to the debt: purchases net of refunds,
	// interest and fees, cash taken out. Negative when more came back than went on.
	Charged float64 `json:"charged"`
	// Paydown is Paid beyond Charged, never below zero — the part that counts
	// toward the month's budget. What was charged already counted as spending
	// in its own category.
	Paydown float64 `json:"paydown"`
	// Owed is what the account owes today, whatever month is being shown.
	Owed float64 `json:"owed"`
}

type Goal struct {
	ID           int     `json:"id"`
	Name         string  `json:"name"`
	TargetAmount float64 `json:"target_amount"`
	TargetDate   *string `json:"target_date"`
	AccountID    *int    `json:"account_id"`
	AccountName  *string `json:"account_name,omitempty"`
	Notes        *string `json:"notes"`
	Achieved     bool    `json:"achieved"`
	// Saved is progress toward the target: for a goal linked to an account, its
	// share of the account's money since StartedOn — money added fills goals in
	// Priority order and money leaving drains them in reverse (internal/goalfill);
	// otherwise the contributions logged by hand.
	Saved float64 `json:"saved"`
	// Priority orders the household's goals, 1 first: money added to an account
	// fills its goals in this order.
	Priority int `json:"priority"`
	// StartedOn is when the goal began counting.
	StartedOn string `json:"started_on"`
	// Month, the first of it, makes this a monthly goal: it applies to that month
	// only, counting what's added inside it. Nil for a long-term goal.
	Month *string `json:"month"`
	// MonthlyAmount is a long-term goal's ongoing monthly share (its latest plan),
	// from MonthlyFrom; nil when it has none. Always nil on a monthly goal.
	MonthlyAmount *float64 `json:"monthly_amount"`
	MonthlyFrom   *string  `json:"monthly_from"`
	// ParentID, on a monthly goal, is the long-term goal it counts toward: it is
	// that month's chunk of it, and what fills it fills that goal too.
	ParentID   *int    `json:"parent_id"`
	ParentName *string `json:"parent_name,omitempty"`
}

// SavingsLine is one goal's share of a month's budget: what was planned and
// what has been put toward it that month. For a long-term goal Monthly is its
// plan in force that month; for a monthly goal it's the goal's whole target.
type SavingsLine struct {
	GoalID int    `json:"goal_id"`
	Name   string `json:"name"`
	// GoalMonth is set on a monthly goal's line (the month it belongs to) and
	// nil on a long-term goal's.
	GoalMonth   *string `json:"month"`
	AccountID   *int    `json:"account_id"`
	AccountName *string `json:"account_name"`
	Monthly     float64 `json:"monthly_amount"`
	// Moved is what went toward the goal in the month, net of what was drained
	// back out of it (see Goal.Saved), or contributions for a goal with none.
	Moved float64 `json:"moved"`
	// Added is Moved plus, on the account's last line this month, the money
	// added to the account past what its lines took, so a month that saved more
	// than planned says how much. Equal to Moved on every other line, and on
	// the income account, where that extra is left for the bills.
	Added  float64 `json:"added"`
	Saved  float64 `json:"saved"`
	Target float64 `json:"target_amount"`
	// Overspent is this goal's share of the month's savings shortfall: money
	// meant for savings that left the income account as spending instead. It
	// lowers the month, not the goal — that money never reached its account.
	// Always 0 for a goal on the income account itself: spending that reaches
	// its money already lowers Moved.
	Overspent float64 `json:"overspent"`
}

// GoalActivity is one thing that moved a goal in a month. Amount is the goal's
// part of it: positive filled the goal, negative drained it.
type GoalActivity struct {
	Date   string  `json:"date"`
	Amount float64 `json:"amount"`
	// Transaction is the row on the goal's account this came from; nil for a
	// contribution logged by hand, which carries Note instead.
	Transaction *Transaction `json:"transaction"`
	Note        string       `json:"note"`
}

// Trade is one entry in an investment account's trade log. Side is one of the
// portfolio.Side* constants. Amount is the dollar figure (see portfolio.CashAmount).
type Trade struct {
	ID           int     `json:"id"`
	AccountID    int     `json:"account_id"`
	Symbol       string  `json:"symbol"`
	SecurityName *string `json:"security_name"`
	Side         string  `json:"side"`
	TradeDate    string  `json:"trade_date"`
	Shares       float64 `json:"shares"`
	Price        float64 `json:"price"`
	Fees         float64 `json:"fees"`
	Amount       float64 `json:"amount"`
	Notes        *string `json:"notes"`
	CreatedAt    string  `json:"created_at"`
}

// Security is the latest known price for a symbol. It is market data shared by
// every household, not something any one household owns.
type Security struct {
	Symbol        string   `json:"symbol"`
	Name          *string  `json:"name"`
	QuoteType     *string  `json:"quote_type"`
	Currency      string   `json:"currency"`
	Exchange      *string  `json:"exchange"`
	Price         float64  `json:"price"`
	PreviousClose *float64 `json:"previous_close"`
	// PriceTime is nil when the price was seeded from a trade and no quote has
	// ever been fetched for the symbol.
	PriceTime  *string `json:"price_time"`
	FetchError *string `json:"fetch_error"`
}

// DeviceKey lets one phone's Shortcut log entries without the session cookie.
// The key itself is only ever returned once, from CreateDeviceKey.
type DeviceKey struct {
	ID          int        `json:"id"`
	HouseholdID int        `json:"-"`
	Name        string     `json:"name"`
	AccountID   int        `json:"account_id"`
	AccountName string     `json:"account_name"`
	CreatedAt   time.Time  `json:"created_at"`
	LastUsedAt  *time.Time `json:"last_used_at"`
}

// Chat is one conversation with the assistant. Its transcript is not part of
// this type: it is the raw Messages API history, read and appended through
// ledger.ChatTranscript and ledger.AppendChat.
type Chat struct {
	ID        int    `json:"id"`
	Title     string `json:"title"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	// Context is what the chat started with; nil for a chat with no messages
	// yet, or one from before the assistant had any.
	Context *ChatContext `json:"-"`
}

// ChatContext is the family's instructions and attached files as they stood
// when a chat began. It stays fixed for the chat's life: what came before its
// first question is part of the history every later answer was built on.
type ChatContext struct {
	Instructions string `json:"instructions"`
	FileIDs      []int  `json:"file_ids"`
}

// AssistantFile is a file attached for the assistant to read — a plan, a
// statement summary, notes. The bytes are only loaded to send to the model.
type AssistantFile struct {
	ID        int    `json:"id"`
	Name      string `json:"name"`
	MediaType string `json:"media_type"`
	Size      int    `json:"size"`
	CreatedAt string `json:"created_at"`
}

type NetWorthPoint struct {
	Date             string  `json:"date"`
	TotalAssets      float64 `json:"total_assets"`
	TotalLiabilities float64 `json:"total_liabilities"`
	NetWorth         float64 `json:"net_worth"`
}

// DateOnly is the wire and storage format for every date in the app.
const DateOnly = "2006-01-02"

// ParseDate parses a YYYY-MM-DD string into a UTC-midnight time.
func ParseDate(s string) (time.Time, error) {
	return time.Parse(DateOnly, s)
}
