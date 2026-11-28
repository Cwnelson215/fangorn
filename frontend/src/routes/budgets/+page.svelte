<script lang="ts">
	import AccountOptions from '$lib/components/AccountOptions.svelte';
	import { onMount } from 'svelte';
	import {
		achieveGoal,
		contributeToGoal,
		createGoal,
		createTransfer,
		deleteGoal,
		getAccounts,
		getBudgets,
		getCategories,
		getGoal,
		getGoalActivity,
		getGoals,
		getSettings,
		getTransactions,
		reopenGoal,
		reorderGoals,
		setBudget,
		setDebtPlan,
		setIncomePlan,
		stopBudget,
		updateGoal,
		updateSettings
	} from '$lib/api';
	import type {
		Account,
		Budget,
		Category,
		DebtLine,
		Goal,
		GoalActivity,
		GoalInput,
		IncomeLine,
		SavingsLine,
		ScheduledItem,
		Transaction
	} from '$lib/types';
	import {
		formatCurrency,
		formatDate,
		formatMonth,
		formatSigned,
		monthEnd,
		monthStart,
		shiftMonth,
		today
	} from '$lib/format';
	import Modal from '$lib/components/Modal.svelte';
	import Field from '$lib/components/Field.svelte';
	import Button from '$lib/components/Button.svelte';
	import BudgetBar from '$lib/components/BudgetBar.svelte';
	import ActivityDropdown, { type ActivityRow } from '$lib/components/ActivityDropdown.svelte';
	import { budgetPace, incomePace } from '$lib/budget';

	let month = $state(monthStart());
	let budgets: Budget[] = $state([]);
	let unbudgeted = $state(0);
	let income: IncomeLine = $state({ expected: 0, received: 0, scheduled: 0, scheduled_items: [] });
	let savings: SavingsLine[] = $state([]);
	let shortfall = $state(0);
	let debts: DebtLine[] = $state([]);
	// Where income lands, and savings are moved from.
	let incomeAccountId = $state(0);
	let budgetsLoading = $state(false);
	// Bumped each time the month's numbers reload, so an open list of
	// transactions under a line reloads with them.
	let loadedCount = $state(0);
	let goals: Goal[] = $state([]);
	let categories: Category[] = $state([]);
	let accounts: Account[] = $state([]);
	let loading = $state(true);
	let loadError = $state<string | null>(null);

	// Budget form
	let budgetModalOpen = $state(false);
	let budgetSaving = $state(false);
	let budgetError = $state<string | null>(null);
	let budgetCategoryId = $state(0);
	let budgetAmount = $state('');

	// Goal form
	let goalModalOpen = $state(false);
	let editingGoal = $state<Goal | null>(null);
	let goalSaving = $state(false);
	let goalDeleting = $state(false);
	let goalError = $state<string | null>(null);
	let goalName = $state('');
	let goalTarget = $state('');
	let goalDate = $state('');
	let goalAccountId = $state(0);
	// On a monthly goal: the long-term goal it counts toward (0 for none).
	let goalParentId = $state(0);
	// The long-term goals a monthly goal can count toward: the ones saving into
	// the same account (plus the one it already names, should that be reached).
	let parentChoices = $derived(
		goalAccountId
			? goals.filter(
					(g) => g.account_id === goalAccountId && (!g.achieved || g.id === goalParentId)
				)
			: []
	);
	let goalNotes = $state('');
	let goalMonthly = $state('');
	// "YYYY-MM": the month a long-term goal's monthly share applies from.
	let goalMonthlyFrom = $state('');
	// Set when the form is for a monthly goal: the first of its month.
	let goalMonth = $state<string | null>(null);

	// "Add money" to a goal: a transfer into its account, or a contribution
	// logged by hand when it has none.
	let contribModalOpen = $state(false);
	let contribGoal = $state<Pick<Goal, 'id' | 'name' | 'account_id'> | null>(null);
	let contribFromId = $state(0);
	let contribSaving = $state(false);
	let contribError = $state<string | null>(null);
	let contribAmount = $state('');
	let contribDate = $state(today());

	onMount(load);

	async function load() {
		loading = true;
		loadError = null;
		try {
			let settings;
			[, goals, categories, accounts, settings] = await Promise.all([
				loadBudgets(),
				getGoals(),
				getCategories(),
				getAccounts(),
				getSettings()
			]);
			incomeAccountId = settings.income_account_id ?? 0;
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not load budgets and goals';
		} finally {
			loading = false;
		}
	}

	// Budgets reload on their own when the month changes, without refetching the
	// goals, categories, and accounts that don't depend on it.
	async function loadBudgets() {
		const requested = month;
		budgetsLoading = true;
		try {
			const data = await getBudgets(requested);
			if (requested !== month) return; // a later month change won
			budgets = data.budgets;
			unbudgeted = data.unbudgeted_spent;
			income = data.income;
			savings = data.savings;
			shortfall = data.savings_shortfall;
			debts = data.debts;
			loadedCount++;
		} finally {
			if (requested === month) budgetsLoading = false;
		}
	}

	async function goToMonth(next: string) {
		month = next;
		loadError = null;
		try {
			await loadBudgets();
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not load budgets';
		}
	}

	let isCurrentMonth = $derived(month === monthStart());
	let expenseCategories = $derived(
		categories.filter((c) => c.kind === 'expense' && !c.archived)
	);
	let budgetedIds = $derived(new Set(budgets.map((b) => b.category_id)));

	let spendBudgets = $derived(budgets.filter((b) => b.kind === 'expense'));
	let totalBudget = $derived(spendBudgets.reduce((sum, b) => sum + b.amount, 0));
	let totalSpent = $derived(spendBudgets.reduce((sum, b) => sum + b.spent, 0));
	let totalScheduled = $derived(spendBudgets.reduce((sum, b) => sum + b.scheduled, 0));
	let totalExpected = $derived(income.expected);
	let incomeReceived = $derived(income.received);
	let incomeScheduled = $derived(income.scheduled);
	// Shown once there's a plan or any income at all.
	let showIncome = $derived(income.expected > 0.005 || income.received > 0.005 || income.scheduled > 0.005);
	let totalSavingsPlanned = $derived(savings.reduce((sum, l) => sum + l.monthly_amount, 0));
	let totalMoved = $derived(savings.reduce((sum, l) => sum + l.moved, 0));
	let totalDebtPlanned = $derived(debts.reduce((sum, l) => sum + l.monthly_amount, 0));
	let totalPaydown = $derived(debts.reduce((sum, l) => sum + l.paydown, 0));
	let showDebt = $derived(totalDebtPlanned > 0.005 || totalPaydown > 0.005);
	// What the plan leaves over: expected income less budgeted spending, the
	// month's savings and the debt it means to pay down.
	let planLeft = $derived(totalExpected - totalBudget - totalSavingsPlanned - totalDebtPlanned);
	let showPlan = $derived(income.expected > 0.005 || savings.length > 0 || totalDebtPlanned > 0.005);

	// Expected income form: one amount for all income, whatever its category.
	let incomeModalOpen = $state(false);
	let incomeAmount = $state('');
	let incomeSaving = $state(false);
	let incomeError = $state<string | null>(null);

	function openIncomePlan() {
		incomeAmount = income.expected ? String(income.expected) : '';
		incomeError = null;
		incomeModalOpen = true;
	}

	// A blank amount stops the plan from this month on.
	async function saveIncomePlan(event: Event) {
		event.preventDefault();
		incomeSaving = true;
		incomeError = null;
		try {
			await setIncomePlan(Math.abs(parseFloat(incomeAmount) || 0) || null, month);
			incomeModalOpen = false;
			await loadBudgets();
		} catch (e) {
			incomeError = e instanceof Error ? e.message : 'Could not save expected income';
		} finally {
			incomeSaving = false;
		}
	}

	// Planned paydown form
	let debtModalOpen = $state(false);
	let debtLine = $state<DebtLine | null>(null);
	let debtAmount = $state('');
	let debtSaving = $state(false);
	let debtError = $state<string | null>(null);

	function openDebtPlan(line: DebtLine) {
		debtLine = line;
		debtAmount = line.monthly_amount ? String(line.monthly_amount) : '';
		debtError = null;
		debtModalOpen = true;
	}

	// A blank amount stops the plan from this month on.
	async function saveDebtPlan(event: Event) {
		event.preventDefault();
		if (!debtLine) return;
		debtSaving = true;
		debtError = null;
		try {
			await setDebtPlan(debtLine.account_id, Math.abs(parseFloat(debtAmount) || 0) || null, month);
			debtModalOpen = false;
			await loadBudgets();
		} catch (e) {
			debtError = e instanceof Error ? e.message : 'Could not save the plan';
		} finally {
			debtSaving = false;
		}
	}

	async function chooseIncomeAccount(id: number) {
		const previous = incomeAccountId;
		incomeAccountId = id;
		try {
			const saved = await updateSettings({ income_account_id: id || null });
			incomeAccountId = saved.income_account_id ?? 0;
		} catch (e) {
			incomeAccountId = previous;
			loadError = e instanceof Error ? e.message : 'Could not save the income account';
		}
	}

	function openBudget() {
		const pool = expenseCategories;
		budgetCategoryId = pool.find((c) => !budgetedIds.has(c.id))?.id ?? pool[0]?.id ?? 0;
		budgetAmount = '';
		budgetError = null;
		budgetModalOpen = true;
	}

	function editBudget(budget: Budget) {
		budgetCategoryId = budget.category_id;
		budgetAmount = String(budget.amount);
		budgetError = null;
		budgetModalOpen = true;
	}

	async function saveBudget(event: Event) {
		event.preventDefault();
		if (!budgetCategoryId || !budgetAmount) return;

		budgetSaving = true;
		budgetError = null;
		try {
			await setBudget(budgetCategoryId, Math.abs(parseFloat(budgetAmount) || 0), month);
			budgetModalOpen = false;
			await loadBudgets();
		} catch (e) {
			budgetError = e instanceof Error ? e.message : 'Could not save the budget';
		} finally {
			budgetSaving = false;
		}
	}

	async function endBudget(budget: Budget) {
		try {
			await stopBudget(budget.id, month);
			await loadBudgets();
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not stop the budget';
		}
	}

	function openGoalCreate(forMonth: string | null = null) {
		editingGoal = null;
		goalMonth = forMonth;
		goalMonthlyFrom = month.slice(0, 7);
		goalName = '';
		goalTarget = '';
		goalDate = '';
		goalAccountId = 0;
		goalParentId = 0;
		goalNotes = '';
		goalMonthly = '';
		goalError = null;
		goalModalOpen = true;
	}

	function openGoalEdit(goal: Goal) {
		editingGoal = goal;
		goalMonth = goal.month;
		// Starting where the plan in force starts, if that's later than the month
		// in view, so saving without touching it changes nothing.
		const from = goal.monthly_from?.slice(0, 7) ?? '';
		goalMonthlyFrom = from > month.slice(0, 7) ? from : month.slice(0, 7);
		goalName = goal.name;
		goalTarget = String(goal.target_amount);
		goalDate = goal.target_date ?? '';
		goalAccountId = goal.account_id ?? 0;
		goalParentId = goal.parent_id ?? 0;
		goalNotes = goal.notes ?? '';
		goalMonthly = goal.monthly_amount != null ? String(goal.monthly_amount) : '';
		goalError = null;
		goalModalOpen = true;
	}

	function buildGoal(): GoalInput {
		return {
			name: goalName.trim(),
			target_amount: Math.abs(parseFloat(goalTarget) || 0),
			target_date: goalDate || null,
			account_id: goalAccountId || null,
			notes: goalNotes.trim() || null,
			month: goalMonth ? goalMonth.slice(0, 7) : null,
			monthly_amount:
				!goalMonth && parseFloat(goalMonthly) > 0 ? Math.abs(parseFloat(goalMonthly)) : null,
			monthly_from: goalMonth ? null : goalMonthlyFrom || null,
			parent_id:
				goalMonth && parentChoices.some((g) => g.id === goalParentId) ? goalParentId : null
		};
	}

	// A monthly goal is edited from its line; the line doesn't carry the whole
	// goal (its notes), so fetch it first.
	async function editMonthlyGoal(goalId: number) {
		try {
			openGoalEdit(await getGoal(goalId));
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not load the goal';
		}
	}

	async function saveGoal(event: Event) {
		event.preventDefault();
		if (!goalName.trim() || !goalTarget) return;

		goalSaving = true;
		goalError = null;
		try {
			if (editingGoal) {
				await updateGoal(editingGoal.id, buildGoal());
			} else {
				await createGoal(buildGoal());
			}
			goalModalOpen = false;
			await load();
		} catch (e) {
			goalError = e instanceof Error ? e.message : 'Could not save the goal';
		} finally {
			goalSaving = false;
		}
	}

	async function removeGoal() {
		if (!editingGoal) return;
		goalDeleting = true;
		goalError = null;
		try {
			await deleteGoal(editingGoal.id);
			goalModalOpen = false;
			await load();
		} catch (e) {
			goalError = e instanceof Error ? e.message : 'Could not delete the goal';
		} finally {
			goalDeleting = false;
		}
	}

	function openContribute(goal: Pick<Goal, 'id' | 'name' | 'account_id'>, suggested = 0) {
		contribGoal = goal;
		contribAmount = suggested > 0 ? suggested.toFixed(2) : '';
		// From the income account, unless that's where the goal's money lives.
		contribFromId =
			incomeAccountId && incomeAccountId !== goal.account_id
				? incomeAccountId
				: (accounts.find((a) => a.id !== goal.account_id)?.id ?? 0);
		contribDate = today();
		contribError = null;
		contribModalOpen = true;
	}

	async function saveContribution(event: Event) {
		event.preventDefault();
		if (!contribGoal || !contribAmount) return;

		contribSaving = true;
		contribError = null;
		try {
			const amount = Math.abs(parseFloat(contribAmount) || 0);
			if (contribGoal.account_id) {
				// A transfer into the goal's account is what counts toward it — this
				// month's line and the goal overall — so the money really moves.
				await createTransfer({
					from_account_id: contribFromId,
					to_account_id: contribGoal.account_id,
					amount,
					date: contribDate,
					description: `Savings: ${contribGoal.name}`,
					notes: null
				});
			} else {
				await contributeToGoal(contribGoal.id, amount, contribDate);
			}
			contribModalOpen = false;
			await load();
		} catch (e) {
			contribError = e instanceof Error ? e.message : 'Could not record the contribution';
		} finally {
			contribSaving = false;
		}
	}

	async function toggleAchieved(goal: Goal) {
		try {
			await (goal.achieved ? reopenGoal(goal.id) : achieveGoal(goal.id));
			await load();
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not update the goal';
		}
	}

	// Swap a goal with its neighbour in a list shown in priority order. Money
	// added to an account fills its goals top to bottom.
	async function moveGoal(ids: number[], index: number, by: -1 | 1) {
		const j = index + by;
		if (j < 0 || j >= ids.length) return;
		const next = [...ids];
		[next[index], next[j]] = [next[j], next[index]];
		try {
			await reorderGoals(next);
			await load();
		} catch (e) {
			loadError = e instanceof Error ? e.message : 'Could not reorder the goals';
		}
	}

	// The transactions behind each line, for its dropdown. Each list adds up to
	// the number on the line's bar.
	const txnRow = (t: Transaction, ...detail: (string | null | undefined)[]): ActivityRow => ({
		key: t.id,
		date: t.date,
		description: t.description,
		detail: detail.filter(Boolean).join(' · '),
		amount: t.amount
	});

	// An expense category holds expenses and refunds, so the category alone
	// picks out exactly what the budget counted.
	async function budgetActivity(budget: Budget): Promise<ActivityRow[]> {
		const txns = await getTransactions({
			category_id: budget.category_id,
			from: month,
			to: monthEnd(month),
			limit: 500
		});
		return [
			...scheduledRows(budget.scheduled_items, -1),
			...txns.map((t) => txnRow(t, t.kind === 'refund' ? 'Refund' : '', t.merchant, t.account_name))
		];
	}

	// Every income transaction in the month, whatever its category — exactly
	// what Income counts.
	async function incomeActivity(): Promise<ActivityRow[]> {
		const txns = await getTransactions({ kind: 'income', from: month, to: monthEnd(month), limit: 500 });
		return [
			...scheduledRows(income.scheduled_items, 1),
			...txns.map((t) => txnRow(t, t.category_name ?? 'Uncategorized', t.account_name))
		];
	}

	// What's still to post from recurring rules comes first: it is dated later
	// than anything that has happened, and counts toward the bar's "scheduled",
	// not its "spent".
	function scheduledRows(items: ScheduledItem[], sign: 1 | -1): ActivityRow[] {
		return [...items].reverse().map(
			(s): ActivityRow => ({
				key: `s${s.rule_id}-${s.date}`,
				date: s.date,
				description: s.name,
				detail: [s.auto_post ? 'Scheduled' : 'Scheduled · log by hand', s.vendor, s.account_name]
					.filter(Boolean)
					.join(' · '),
				amount: sign * s.amount,
				pending: true
			})
		);
	}

	// A goal on a shared account often holds only part of a transaction; the
	// row shows that part and says what it was part of.
	async function savingsActivity(line: SavingsLine): Promise<ActivityRow[]> {
		return goalRows(await getGoalActivity(line.goal_id, month));
	}

	// The same for a long-term goal's whole life, on its card.
	async function goalActivity(goal: Goal): Promise<ActivityRow[]> {
		return goalRows(await getGoalActivity(goal.id, 'all'));
	}

	function goalRows(activity: GoalActivity[]): ActivityRow[] {
		return activity.map((a, i) => {
			const t = a.transaction;
			if (!t) {
				return { key: `c${i}`, date: a.date, description: a.note || 'Added by hand', amount: a.amount };
			}
			const whole = Math.abs(a.amount - t.amount) < 0.005;
			const kind = t.kind === 'transfer' ? 'Transfer' : t.kind === 'income' ? 'Income' : '';
			return {
				...txnRow(t, kind, t.merchant, whole ? '' : `of ${formatSigned(t.amount)}`),
				amount: a.amount
			};
		});
	}

	// Everything on the card or loan in the month: payments in, and the charges
	// they are measured against. A dropped balance counts as neither.
	async function debtActivity(line: DebtLine): Promise<ActivityRow[]> {
		const txns = await getTransactions({
			account_id: line.account_id,
			from: month,
			to: monthEnd(month),
			limit: 500
		});
		return txns
			.filter((t) => t.kind !== 'adjustment')
			.map((t) => txnRow(t, t.debt_payment ? 'Payment' : t.category_name, t.merchant));
	}

	// "Oct" for a month's first day, for the "Oct only" tag on a monthly goal.
	const monthShort = (m: string) =>
		new Date(m + 'T00:00:00').toLocaleDateString('en-US', { month: 'short' });

	const pct = (a: number, b: number) => (b <= 0 ? 0 : Math.min(100, Math.max(0, (a / b) * 100)));
</script>

<div class="page">
	<div class="page-header">
		<div>
			<h1>Budgets &amp; Goals</h1>
		</div>
	</div>

	{#if loadError}
		<p class="error-text">{loadError}</p>
	{/if}

	{#if loading}
		<p class="muted">Loading…</p>
	{:else}
		<section class="card">
			<div class="section-head">
				<h2>Monthly Budgets</h2>
				<span class="head-actions">
					{#if income.expected <= 0.005}
						<Button variant="secondary" size="sm" onclick={openIncomePlan}>Expect Income</Button>
					{/if}
					<Button size="sm" onclick={openBudget} disabled={expenseCategories.length === 0}>
						Set a Budget
					</Button>
				</span>
			</div>

			<div class="month-nav">
				<Button variant="ghost" size="sm" onclick={() => goToMonth(shiftMonth(month, -1))}>
					‹ <span class="neighbor">{formatMonth(shiftMonth(month, -1))}</span>
				</Button>
				<strong class="month-label" class:loading={budgetsLoading}>{formatMonth(month)}</strong>
				<Button variant="ghost" size="sm" onclick={() => goToMonth(shiftMonth(month, 1))}>
					<span class="neighbor">{formatMonth(shiftMonth(month, 1))}</span> ›
				</Button>
				{#if !isCurrentMonth}
					<Button variant="secondary" size="sm" onclick={() => goToMonth(monthStart())}>
						This month
					</Button>
				{/if}
			</div>

			{#if showPlan}
				<div class="plan" class:with-debt={showDebt}>
					<div>
						<span class="plan-label">Income</span>
						<span class="plan-value">{formatCurrency(totalExpected)}</span>
						<span class="muted small">{formatCurrency(incomeReceived)} received</span>
					</div>
					<span class="plan-op" aria-hidden="true">−</span>
					<div>
						<span class="plan-label">Spending</span>
						<span class="plan-value">{formatCurrency(totalBudget)}</span>
						<span class="muted small">{formatCurrency(totalSpent + unbudgeted)} spent</span>
					</div>
					<span class="plan-op" aria-hidden="true">−</span>
					<div>
						<span class="plan-label">Savings</span>
						<span class="plan-value">{formatCurrency(totalSavingsPlanned)}</span>
						<span class="muted small">
							{formatCurrency(Math.max(0, totalMoved - shortfall))} saved
							{#if shortfall > 0.005}·&nbsp;<span class="neg">{formatCurrency(shortfall)} spent</span>{/if}
						</span>
					</div>
					{#if showDebt}
						<span class="plan-op" aria-hidden="true">−</span>
						<div>
							<span class="plan-label">Debt</span>
							<span class="plan-value">{formatCurrency(totalDebtPlanned)}</span>
							<span class="muted small">{formatCurrency(totalPaydown)} paid down</span>
						</div>
					{/if}
					<span class="plan-op" aria-hidden="true">=</span>
					<div>
						<span class="plan-label">{planLeft >= 0 ? 'Left over' : 'Short'}</span>
						<span class="plan-value" class:pos={planLeft > 0} class:neg={planLeft < 0}>
							{formatCurrency(Math.abs(planLeft))}
						</span>
						<span class="muted small">
							{formatCurrency(incomeReceived - totalSpent - unbudgeted - totalMoved - totalPaydown)} actually left
						</span>
					</div>
				</div>
			{/if}

			<label class="income-account">
				<span>Income lands in</span>
				<select value={incomeAccountId} onchange={(e) => chooseIncomeAccount(Number(e.currentTarget.value))}>
					<option value={0}>Choose an account…</option>
					<AccountOptions {accounts} />
				</select>
			</label>

			{#if showIncome}
				<!-- Beyond what's already scheduled, so a recurring paycheck isn't counted twice. -->
				{@const toCome = income.expected - income.received - income.scheduled}
				<h3 class="sub-head">Income</h3>
				<div class="list">
					<div class="item">
						<div class="item-head">
							<span class="item-name">Income</span>
							<span class="item-actions">
								<Button variant="ghost" size="sm" onclick={openIncomePlan}>
									{income.expected > 0.005 ? 'Edit' : 'Set expected'}
								</Button>
							</span>
						</div>
						{#if income.expected > 0.005}
							<BudgetBar
								spent={income.received}
								amount={income.expected}
								scheduled={income.scheduled}
								color="var(--pos)"
								pace={incomePace(month)}
							/>
						{/if}
						<div class="item-foot muted">
							{formatCurrency(income.received)}{#if income.expected > 0.005}{' '}of
								{formatCurrency(income.expected)}{/if} received
							{#if income.scheduled > 0}
								· {formatCurrency(income.scheduled)} scheduled
							{/if}
							{#if income.expected > 0.005 && toCome > 0.005}
								· {formatCurrency(toCome)} still to come
							{:else if income.expected > 0.005 && income.received > income.expected + 0.005}
								· <span class="pos">{formatCurrency(income.received - income.expected)} more than expected</span>
							{/if}
						</div>
						<ActivityDropdown
							load={incomeActivity}
							stamp={loadedCount}
							empty="No income in {formatMonth(month)}."
						/>
					</div>
				</div>
			{/if}

			<div class="sub-row">
				<h3 class="sub-head">Savings</h3>
				<Button variant="ghost" size="sm" onclick={() => openGoalCreate(month)}>
					+ Add a monthly goal
				</Button>
			</div>
			{#if savings.length === 0}
				<p class="muted small">
					Nothing set aside for {formatMonth(month)} yet. Add a goal just for this month, or give a
					long-term goal a monthly amount.
				</p>
			{/if}
			{#if savings.length > 0}
				{#if shortfall > 0.005}
					<p class="muted small shortfall">
						More went out of {accounts.find((a) => a.id === incomeAccountId)?.name ?? 'the income account'}
						than this month's income less the savings planned, so
						<strong class="neg">{formatCurrency(shortfall)}</strong> of this month's savings was spent. It's
						split across the goals by their monthly amounts.
					</p>
				{/if}
				<p class="muted small">
					Money added to an account fills its goals top to bottom, each up to its share of the
					month. Spending that dips into savings comes off the bottom first.
				</p>
				<div class="list">
					{#each savings as line, i (line.goal_id)}
						{@const toGo = line.monthly_amount - line.added}
						{@const over = line.added - line.monthly_amount}
						<div class="item">
							<div class="item-head">
								<span class="item-name">
									{line.name}
									{#if line.month}<span class="chip">{monthShort(line.month)} only</span>{/if}
									{#if line.account_name}<span class="muted small">→ {line.account_name}</span>{/if}
								</span>
								<span class="item-actions">
									{#if savings.length > 1}
										<Button
											variant="ghost"
											size="sm"
											label="Move up"
											disabled={i === 0}
											onclick={() => moveGoal(savings.map((l) => l.goal_id), i, -1)}>↑</Button
										>
										<Button
											variant="ghost"
											size="sm"
											label="Move down"
											disabled={i === savings.length - 1}
											onclick={() => moveGoal(savings.map((l) => l.goal_id), i, 1)}>↓</Button
										>
									{/if}
									{#if line.month}
										<Button variant="ghost" size="sm" onclick={() => editMonthlyGoal(line.goal_id)}>
											Edit
										</Button>
									{/if}
									<!-- Income already lands where this goal's money lives; it fills by itself. -->
									{#if !line.account_id || line.account_id !== incomeAccountId}
										<Button
											variant="ghost"
											size="sm"
											onclick={() =>
												openContribute(
													{ id: line.goal_id, name: line.name, account_id: line.account_id },
													Math.max(0, toGo)
												)}
										>
											Add money
										</Button>
									{/if}
								</span>
							</div>
							<BudgetBar
								spent={line.added}
								amount={line.monthly_amount}
								color="var(--info)"
								pace={incomePace(month)}
							/>
							<div class="item-foot muted">
								{formatCurrency(line.added)} of {formatCurrency(line.monthly_amount)} this month
								{#if over > 0.005}· <span class="pos">{formatCurrency(over)} over</span>{/if}
								{#if line.overspent > 0.005}
									· <span class="neg">−{formatCurrency(line.overspent)} spent from savings</span>
									{#if line.added > 0.005}= {formatCurrency(Math.max(0, line.added - line.overspent))} saved{/if}
								{/if}
								{#if toGo > 0.005}· {formatCurrency(toGo)} to go{/if}
								{#if !line.month}
									· {formatCurrency(line.saved)} of {formatCurrency(line.target_amount)} overall
								{/if}
							</div>
							<ActivityDropdown
								load={() => savingsActivity(line)}
								stamp={loadedCount}
								label="Transactions & transfers"
								empty="Nothing has gone toward this in {formatMonth(month)}."
							/>
						</div>
					{/each}
				</div>
			{/if}

			{#if debts.length > 0}
				<h3 class="sub-head">Debt</h3>
				<p class="muted small">
					Paying a card or loan counts toward the month only beyond what was newly charged to it —
					those purchases already count in their own categories.
				</p>
				<div class="list">
					{#each debts as line (line.account_id)}
						{@const toGo = line.monthly_amount - line.paydown}
						<div class="item">
							<div class="item-head">
								<span class="item-name">{line.account_name}</span>
								<span class="item-actions">
									<Button variant="ghost" size="sm" onclick={() => openDebtPlan(line)}>
										{line.monthly_amount > 0 ? 'Edit plan' : 'Plan a paydown'}
									</Button>
								</span>
							</div>
							{#if line.monthly_amount > 0}
								<BudgetBar
									spent={line.paydown}
									amount={line.monthly_amount}
									color="var(--info)"
									pace={incomePace(month)}
								/>
							{/if}
							<div class="item-foot muted">
								{formatCurrency(line.paid)} paid
								{#if line.charged > 0.005}
									· {formatCurrency(line.charged)} new charges
								{:else if line.charged < -0.005}
									· {formatCurrency(-line.charged)} came back
								{/if}
								· {formatCurrency(line.paydown)}{#if line.monthly_amount > 0}
										{' '}of {formatCurrency(line.monthly_amount)}{/if} paid down
								{#if toGo > 0.005}· {formatCurrency(toGo)} to go{/if}
								· {formatCurrency(line.owed)} owed now
							</div>
							<ActivityDropdown
								load={() => debtActivity(line)}
								stamp={loadedCount}
								label="Payments & charges"
								empty="No payments or charges in {formatMonth(month)}."
							/>
						</div>
					{/each}
				</div>
			{/if}

			{#if spendBudgets.length > 0}
				<h3 class="sub-head">Spending</h3>
			{/if}

			{#if spendBudgets.length === 0}
				<p class="muted small">
					{#if isCurrentMonth}
						{income.expected > 0.005 ? 'No spending budgets yet.' : 'No budgets set.'} Pick a category
						and a monthly limit to track spending against it, or <strong>Expect Income</strong> to plan
						what comes in.
					{:else}
						No budgets in {formatMonth(month)}.
					{/if}
					{#if unbudgeted > 0}
						{formatCurrency(unbudgeted)} spent in {formatMonth(month)}.
					{/if}
				</p>
			{:else}
				<div class="summary">
					<span>
						<strong class:neg={totalSpent > totalBudget}>{formatCurrency(totalSpent)}</strong>
						spent
						{#if totalScheduled > 0}
							+ {formatCurrency(totalScheduled)} scheduled
						{/if}
						of {formatCurrency(totalBudget)} budgeted
						{#if unbudgeted > 0}
							· {formatCurrency(unbudgeted)} unbudgeted
						{/if}
					</span>
				</div>

				<div class="list">
					{#each spendBudgets as budget (budget.id)}
						{@const pace = budgetPace(budget, month)}
						{@const remaining = budget.amount - budget.spent - budget.scheduled}
						<div class="item">
							<div class="item-head">
								<span class="item-name">{budget.category_name}</span>
								<span class="item-actions">
									<Button variant="ghost" size="sm" onclick={() => editBudget(budget)}>Edit</Button>
									<Button variant="ghost" size="sm" onclick={() => endBudget(budget)}>
										Stop
									</Button>
								</span>
							</div>
							<BudgetBar
								spent={budget.spent}
								amount={budget.amount}
								scheduled={budget.scheduled}
								color="var(--pos)"
								{pace}
							/>
							<div class="item-foot muted">
								{formatCurrency(budget.spent)} of {formatCurrency(budget.amount)}
								{#if budget.scheduled > 0}
									· {formatCurrency(budget.scheduled)} scheduled
								{/if}
								{#if pace.status === 'over'}
									·
									<span class="neg">
										{formatCurrency(budget.spent - budget.amount)} over
									</span>
								{:else if pace.status === 'committed'}
									·
									<span class="warn-text">
										{formatCurrency(-remaining)} over once scheduled charges post
									</span>
								{:else}
									· {formatCurrency(remaining)} left
								{/if}
							</div>
							<ActivityDropdown
								load={() => budgetActivity(budget)}
								stamp={loadedCount}
								empty="Nothing spent here in {formatMonth(month)}."
							/>
						</div>
					{/each}
				</div>
				<p class="muted hint">
					{#if totalScheduled > 0 || incomeScheduled > 0}
						Striped: recurring charges{incomeScheduled > 0 ? ' and income' : ''} scheduled but not posted yet.
					{/if}
					Stopping a budget ends it from {formatMonth(month)} on. Earlier months keep it.
				</p>
			{/if}
		</section>

		<section class="card">
			<div class="section-head">
				<h2>Long-term Goals</h2>
				<Button size="sm" onclick={() => openGoalCreate()}>Add a Goal</Button>
			</div>

			{#if goals.length === 0}
				<p class="muted small">
					No long-term goals yet. One is how much you want to add to an account over time, with an
					optional share of each month's budget. Goals for a single month live in that month's
					Savings above.
				</p>
			{:else}
				<div class="list">
					{#each goals as goal, i (goal.id)}
						<div class="item" class:achieved={goal.achieved}>
							<div class="item-head">
								<span class="item-name">
									{goal.name}
									{#if goal.achieved}<span class="chip">Reached</span>{/if}
								</span>
								<span class="item-actions">
									{#if goals.length > 1}
										<Button
											variant="ghost"
											size="sm"
											label="Move up"
											disabled={i === 0}
											onclick={() => moveGoal(goals.map((g) => g.id), i, -1)}>↑</Button
										>
										<Button
											variant="ghost"
											size="sm"
											label="Move down"
											disabled={i === goals.length - 1}
											onclick={() => moveGoal(goals.map((g) => g.id), i, 1)}>↓</Button
										>
									{/if}
									{#if !goal.achieved && goal.account_id !== incomeAccountId}
										<Button variant="ghost" size="sm" onclick={() => openContribute(goal)}>
											Add money
										</Button>
									{/if}
									<Button variant="ghost" size="sm" onclick={() => toggleAchieved(goal)}>
										{goal.achieved ? 'Reopen' : 'Mark reached'}
									</Button>
									<Button variant="ghost" size="sm" onclick={() => openGoalEdit(goal)}>Edit</Button>
								</span>
							</div>
							<div class="bar">
								<div
									class="bar-fill"
									style="width: {pct(goal.saved, goal.target_amount)}%; background: var(--info)"
								></div>
							</div>
							<div class="item-foot muted">
								{formatCurrency(goal.saved)} of {formatCurrency(goal.target_amount)} added
								{#if goal.account_name}to {goal.account_name}{/if}
								since {formatDate(goal.started_on)}
								{#if goal.monthly_amount}
									· {formatCurrency(goal.monthly_amount)}/mo{#if goal.monthly_from && goal.monthly_from > month}
										from {formatMonth(goal.monthly_from)}{/if}
								{/if}
								{#if goal.target_date}· by {formatDate(goal.target_date)}{/if}
							</div>
							<ActivityDropdown
								load={() => goalActivity(goal)}
								stamp={loadedCount}
								label="Transactions & transfers"
								empty="Nothing has gone toward this yet."
							/>
						</div>
					{/each}
				</div>
			{/if}
		</section>
	{/if}
</div>

<Modal bind:open={budgetModalOpen} title="Set a Budget for {formatMonth(month)}">
	<form onsubmit={saveBudget}>
		<Field label="Category" id="budgetCategory">
			<select id="budgetCategory" bind:value={budgetCategoryId} disabled={budgetSaving}>
				{#each expenseCategories as category (category.id)}
					<option value={category.id}>{category.name}</option>
				{/each}
			</select>
		</Field>

		<Field
			label="Monthly limit"
			id="budgetAmount"
			hint="Applies from {formatMonth(month)} until the next change"
		>
			<input
				id="budgetAmount"
				type="number"
				inputmode="decimal"
				step="0.01"
				min="0.01"
				placeholder="0.00"
				bind:value={budgetAmount}
				disabled={budgetSaving}
				required
			/>
		</Field>

		{#if budgetError}
			<p class="error-text">{budgetError}</p>
		{/if}

		<div class="form-actions">
			<Button variant="secondary" onclick={() => (budgetModalOpen = false)}>Cancel</Button>
			<Button type="submit" disabled={budgetSaving || !budgetAmount}>
				{budgetSaving ? 'Saving…' : 'Save Budget'}
			</Button>
		</div>
	</form>
</Modal>

<Modal bind:open={incomeModalOpen} title="Expected Income for {formatMonth(month)}">
	<form onsubmit={saveIncomePlan}>
		<Field
			label="Expected each month"
			id="incomeAmount"
			hint="All income counts toward it, whatever its category. Applies from {formatMonth(month)} until the next change; leave blank for none"
		>
			<input
				id="incomeAmount"
				type="number"
				inputmode="decimal"
				step="0.01"
				min="0"
				placeholder="0.00"
				bind:value={incomeAmount}
				disabled={incomeSaving}
			/>
		</Field>

		{#if incomeError}
			<p class="error-text">{incomeError}</p>
		{/if}

		<div class="form-actions">
			<Button variant="secondary" onclick={() => (incomeModalOpen = false)}>Cancel</Button>
			<Button type="submit" disabled={incomeSaving}>
				{incomeSaving ? 'Saving…' : 'Save Expected Income'}
			</Button>
		</div>
	</form>
</Modal>

<Modal bind:open={debtModalOpen} title="Paydown for {debtLine?.account_name ?? 'this account'}">
	<form onsubmit={saveDebtPlan}>
		<Field
			label="Pay down each month"
			id="debtAmount"
			hint="Beyond what's newly charged. Applies from {formatMonth(month)} until the next change; leave blank for no plan"
		>
			<input
				id="debtAmount"
				type="number"
				inputmode="decimal"
				step="0.01"
				min="0"
				placeholder="0.00"
				bind:value={debtAmount}
				disabled={debtSaving}
			/>
		</Field>

		{#if debtError}
			<p class="error-text">{debtError}</p>
		{/if}

		<div class="form-actions">
			<Button variant="secondary" onclick={() => (debtModalOpen = false)}>Cancel</Button>
			<Button type="submit" disabled={debtSaving}>{debtSaving ? 'Saving…' : 'Save Plan'}</Button>
		</div>
	</form>
</Modal>

<Modal
	bind:open={goalModalOpen}
	title={goalMonth
		? `${editingGoal ? 'Edit' : 'Add'} Goal for ${formatMonth(goalMonth)}`
		: editingGoal
			? 'Edit Goal'
			: 'Add a Long-term Goal'}
>
	<form onsubmit={saveGoal}>
		<Field label="Goal name" id="goalName">
			<input
				id="goalName"
				bind:value={goalName}
				placeholder={goalMonth ? "Refill Zion's" : 'Emergency fund'}
				disabled={goalSaving}
				required
			/>
		</Field>

		<div class="form-row">
			<Field
				label={goalMonth ? 'Amount this month' : 'Amount to add'}
				id="goalTarget"
				hint={goalMonth ? `Only ${formatMonth(goalMonth)} counts` : "On top of what's there today"}
			>
				<input
					id="goalTarget"
					type="number"
					inputmode="decimal"
					step="0.01"
					min="0.01"
					placeholder="0.00"
					bind:value={goalTarget}
					disabled={goalSaving}
					required
				/>
			</Field>
			{#if !goalMonth}
				<Field label="Target date" id="goalDate" hint="Optional">
					<input id="goalDate" type="date" bind:value={goalDate} disabled={goalSaving} />
				</Field>
			{/if}
		</div>

		{#if !goalMonth}
			<div class="form-row">
				<Field label="Each month" id="goalMonthly" hint="Optional — its share of the monthly budget">
					<input
						id="goalMonthly"
						type="number"
						inputmode="decimal"
						step="0.01"
						min="0"
						placeholder="0.00"
						bind:value={goalMonthly}
						disabled={goalSaving}
					/>
				</Field>
				<Field label="Starting" id="goalMonthlyFrom" hint="Applies from this month until you change it">
					<input id="goalMonthlyFrom" type="month" bind:value={goalMonthlyFrom} disabled={goalSaving} />
				</Field>
			</div>
		{/if}

		<Field
			label="Saving into"
			id="goalAccount"
			hint={goalMonth
				? `Money added to this account in ${formatMonth(goalMonth)} counts toward it. Leave unset to log it by hand.`
				: 'Money added to this account counts toward the goal. Leave unset to log it by hand.'}
		>
			<select id="goalAccount" bind:value={goalAccountId} disabled={goalSaving}>
				<option value={0}>Track manually</option>
				<AccountOptions {accounts} />
			</select>
		</Field>

		{#if goalMonth && parentChoices.length > 0}
			<Field
				label="Counts toward"
				id="goalParent"
				hint="Make this month's chunk of a long-term goal: what fills it fills that goal too, and stays there after the month."
			>
				<select id="goalParent" bind:value={goalParentId} disabled={goalSaving}>
					<option value={0}>Nothing else</option>
					{#each parentChoices as g (g.id)}
						<option value={g.id}>{g.name}</option>
					{/each}
				</select>
			</Field>
		{/if}

		<Field label="Notes" id="goalNotes">
			<textarea id="goalNotes" bind:value={goalNotes} disabled={goalSaving}></textarea>
		</Field>

		{#if goalError}
			<p class="error-text">{goalError}</p>
		{/if}

		<div class="form-actions">
			{#if editingGoal}
				<Button variant="danger" onclick={removeGoal} disabled={goalSaving || goalDeleting}>
					{goalDeleting ? 'Deleting…' : 'Delete'}
				</Button>
			{/if}
			<span class="spacer"></span>
			<Button variant="secondary" onclick={() => (goalModalOpen = false)}>Cancel</Button>
			<Button type="submit" disabled={goalSaving || goalDeleting || !goalName.trim() || !goalTarget}>
				{goalSaving ? 'Saving…' : editingGoal ? 'Save Changes' : 'Add Goal'}
			</Button>
		</div>
	</form>
</Modal>

<Modal bind:open={contribModalOpen} title="Add to {contribGoal?.name ?? 'Goal'}">
	<form onsubmit={saveContribution}>
		{#if contribGoal?.account_id}
			<Field
				label="From"
				id="contribFrom"
				hint="Moved as a transfer into {accounts.find((a) => a.id === contribGoal?.account_id)?.name ??
					'the goal account'}"
			>
				<select id="contribFrom" bind:value={contribFromId} disabled={contribSaving} required>
					<AccountOptions accounts={accounts.filter((a) => a.id !== contribGoal?.account_id)} />
				</select>
			</Field>
		{/if}
		<div class="form-row">
			<Field label="Amount" id="contribAmount">
				<input
					id="contribAmount"
					type="number"
					inputmode="decimal"
					step="0.01"
					min="0.01"
					placeholder="0.00"
					bind:value={contribAmount}
					disabled={contribSaving}
					required
				/>
			</Field>
			<Field label="Date" id="contribDate">
				<input id="contribDate" type="date" bind:value={contribDate} disabled={contribSaving} />
			</Field>
		</div>

		{#if contribError}
			<p class="error-text">{contribError}</p>
		{/if}

		<div class="form-actions">
			<Button variant="secondary" onclick={() => (contribModalOpen = false)}>Cancel</Button>
			<Button
				type="submit"
				disabled={contribSaving || !contribAmount || (!!contribGoal?.account_id && !contribFromId)}
			>
				{contribSaving ? 'Saving…' : contribGoal?.account_id ? 'Move money' : 'Add'}
			</Button>
		</div>
	</form>
</Modal>

<style>
	h1 {
		font-size: 1.5rem;
	}

	h2 {
		font-size: 1rem;
	}

	.section-head {
		display: flex;
		justify-content: space-between;
		align-items: center;
		margin-bottom: 1rem;
		gap: 1rem;
	}

	.head-actions {
		display: flex;
		gap: 0.5rem;
		flex-wrap: wrap;
		justify-content: flex-end;
	}

	/* Expected income − budgeted spending = what's left, as a sum. */
	.plan {
		display: grid;
		grid-template-columns: minmax(0, 1fr) auto minmax(0, 1fr) auto minmax(0, 1fr) auto minmax(0, 1fr);
		align-items: center;
		gap: 0.75rem;
		padding: 1rem;
		margin-bottom: 1.25rem;
		background: var(--bg);
		border-radius: var(--radius-sm);
	}

	.plan.with-debt {
		grid-template-columns:
			minmax(0, 1fr) auto minmax(0, 1fr) auto minmax(0, 1fr) auto minmax(0, 1fr)
			auto minmax(0, 1fr);
	}

	.plan > div {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.plan-label {
		font-size: 0.8125rem;
		font-weight: 500;
		color: var(--muted);
	}

	.plan-value {
		font-size: 1.25rem;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
	}

	.plan-op {
		font-size: 1.25rem;
		color: var(--muted-light);
	}

	.pos {
		color: var(--pos);
	}

	.income-account {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		flex-wrap: wrap;
		margin-bottom: 0.5rem;
		font-size: 0.875rem;
		color: var(--muted);
	}

	.income-account select {
		padding: 0.375rem 0.5rem;
		border: 1px solid var(--border);
		border-radius: var(--radius-sm);
		font: inherit;
		background: var(--surface);
		color: var(--ink);
	}

	.shortfall {
		margin: 0 0 0.5rem;
	}

	.sub-row {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 0.5rem;
		margin-top: 1.25rem;
	}

	.sub-row .sub-head {
		margin: 0;
	}

	.sub-head {
		font-size: 0.8125rem;
		font-weight: 600;
		color: var(--muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
		margin: 1.25rem 0 0.5rem;
	}

	@media (max-width: 639px) {
		.plan,
		.plan.with-debt {
			grid-template-columns: 1fr;
			gap: 0.5rem;
		}

		.plan-op {
			display: none;
		}
	}

	.month-nav {
		display: flex;
		align-items: center;
		flex-wrap: wrap;
		gap: 0.5rem;
		margin-bottom: 1rem;
	}

	.month-label {
		min-width: 9rem;
		text-align: center;
		font-size: 0.9375rem;
	}

	.month-label.loading {
		opacity: 0.5;
	}

	.summary {
		font-size: 0.875rem;
		color: var(--muted);
		padding-bottom: 0.75rem;
		border-bottom: 1px solid var(--divider);
		margin-bottom: 0.5rem;
	}

	.summary strong {
		color: var(--ink);
	}

	.list {
		display: flex;
		flex-direction: column;
	}

	.item {
		padding: 0.875rem 0;
		border-bottom: 1px solid var(--line);
	}

	.item:last-child {
		border-bottom: none;
	}

	.item.achieved {
		opacity: 0.6;
	}

	.item-head {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 1rem;
		margin-bottom: 0.5rem;
	}

	.item-name {
		font-weight: 600;
		font-size: 0.9375rem;
		display: flex;
		align-items: center;
		gap: 0.5rem;
	}

	.item-actions {
		display: flex;
		gap: 0.25rem;
	}

	.item-foot {
		font-size: 0.8125rem;
		margin-top: 0.375rem;
	}

	.chip {
		font-size: 0.7rem;
		font-weight: 600;
		padding: 0.1rem 0.45rem;
		border-radius: 4px;
		background: var(--pos-soft);
		color: var(--pos);
	}

	.bar {
		height: 8px;
		background: var(--divider);
		border-radius: 999px;
		overflow: hidden;
	}

	.bar-fill {
		height: 100%;
		border-radius: 999px;
		transition: width 0.3s;
	}

	.hint {
		font-size: 0.75rem;
		margin-top: 0.5rem;
	}

	.small {
		font-size: 0.875rem;
	}

	form {
		display: flex;
		flex-direction: column;
		gap: 1rem;
	}

	.form-row {
		display: flex;
		gap: 1rem;
	}

	.form-actions {
		display: flex;
		align-items: center;
		gap: 0.5rem;
		margin-top: 0.5rem;
		justify-content: flex-end;
	}

	.spacer {
		flex: 1;
	}

	@media (max-width: 639px) {
		/* Arrows either side of the month, like a calendar header. */
		.month-nav {
			justify-content: space-between;
			flex-wrap: nowrap;
			background: var(--bg);
			border-radius: var(--radius-sm);
			padding: 0.125rem;
		}

		.neighbor {
			display: none;
		}

		.month-label {
			min-width: 0;
			flex: 1;
		}

		.month-nav :global(.btn) {
			font-size: 1.25rem;
			line-height: 1;
			min-width: 44px;
			min-height: 40px;
		}

		.month-nav :global(.btn.secondary) {
			font-size: 0.75rem;
		}

		.item-head {
			flex-wrap: wrap;
			row-gap: 0.25rem;
		}

		.item-actions {
			margin-left: auto;
			margin-right: -0.5rem;
		}
	}
</style>
