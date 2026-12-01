<script lang="ts">
	import { onMount } from 'svelte';
	import { page } from '$app/state';
	import {
		getAccount,
		getAccountValueHistory,
		getAccounts,
		getCategories,
		getHoldings,
		getRules,
		getTrades
	} from '$lib/api';
	import type { Account, AccountDetail, Category, Holdings, Slice, Trade } from '$lib/types';
	import { TRADE_SIDE_LABELS, accountKindLabel, holdsSecurities } from '$lib/types';
	import {
		formatCards,
		formatCurrency,
		formatDate,
		formatDateShort,
		formatDayHeading,
		groupByDate,
		formatMarketTime,
		formatPercent,
		formatPrice,
		formatShares,
		formatSigned
	} from '$lib/format';
	import { startPolling } from '$lib/poll';
	import TransactionRow from '$lib/components/TransactionRow.svelte';
	import TransactionEditor, { isEditable } from '$lib/components/TransactionEditor.svelte';
	import HoldingsTable from '$lib/components/HoldingsTable.svelte';
	import DividendsCard from '$lib/components/DividendsCard.svelte';
	import ReconcileModal from '$lib/components/ReconcileModal.svelte';
	import TradeModal from '$lib/components/TradeModal.svelte';
	import ValueHistoryCard from '$lib/components/ValueHistoryCard.svelte';
	import SavingsRateCard from '$lib/components/SavingsRateCard.svelte';
	import GrowthProjectionCard from '$lib/components/GrowthProjectionCard.svelte';
	import PayoffCard from '$lib/components/PayoffCard.svelte';
	import DonutChart from '$lib/components/DonutChart.svelte';
	import Button from '$lib/components/Button.svelte';
	import CloseAccountCard from '$lib/components/CloseAccountCard.svelte';
	import { expectedReturn, MARKET_RETURN, monthlyInflow } from '$lib/projection';

	// Prices are refreshed server-side at most once a minute during market hours,
	// so polling faster than that would only re-read the same numbers.
	const HOLDINGS_POLL_MS = 60_000;

	let detail = $state<AccountDetail | null>(null);
	let holdings = $state<Holdings | null>(null);
	let trades = $state<Trade[]>([]);
	let loading = $state(true);
	let error = $state<string | null>(null);
	let holdingsError = $state<string | null>(null);
	// What the recurring rules put into this account each month, which the
	// projections start from. Null until loaded; zero if they can't be.
	let inflow = $state<number | null>(null);

	let tradeModalOpen = $state(false);
	let reconcileOpen = $state(false);
	let editingTrade = $state<Trade | null>(null);

	// The register's rows open the same forms Activity's do, which need every
	// account (a transfer's other side) and the categories.
	let accounts = $state<Account[]>([]);
	let categories = $state<Category[]>([]);
	let editor = $state<TransactionEditor>();
	let editError = $state<string | null>(null);

	let accountId = $derived(Number(page.params.id));
	let isInvestment = $derived(detail ? holdsSecurities(detail.account.type) : false);

	onMount(() => {
		load();
		return startPolling(refreshHoldings, HOLDINGS_POLL_MS);
	});

	async function load() {
		loading = true;
		error = null;
		editError = null;
		try {
			[detail, accounts, categories] = await Promise.all([
				getAccount(accountId),
				getAccounts(),
				getCategories()
			]);
			if (holdsSecurities(detail.account.type)) {
				[holdings, trades] = await Promise.all([getHoldings(accountId), getTrades(accountId)]);
			}
			if (projects(detail.account.type)) {
				getRules()
					.then((rules) => (inflow = monthlyInflow(rules, accountId)))
					.catch(() => (inflow = 0));
			}
		} catch (e) {
			error = e instanceof Error ? e.message : 'Could not load this account';
		} finally {
			loading = false;
		}
	}

	// A poll only replaces the holdings; the register and trade log can't change
	// without someone saving, which reloads everything.
	async function refreshHoldings() {
		if (!isInvestment) return;
		try {
			holdings = await getHoldings(accountId);
			holdingsError = null;
		} catch (e) {
			holdingsError = e instanceof Error ? e.message : 'Could not refresh prices';
		}
	}

	function openNewTrade() {
		editingTrade = null;
		tradeModalOpen = true;
	}

	function openTrade(trade: Trade) {
		editingTrade = trade;
		tradeModalOpen = true;
	}

	// Checking, savings and cash just hold money; every other type grows or
	// shrinks by itself and gets a history chart and a projection.
	function projects(type: string): boolean {
		return type !== 'checking' && type !== 'savings' && type !== 'cash';
	}

	const history = (days: number) => getAccountValueHistory(accountId, days);

	// What the projection starts from: the cash's yield blended with a market
	// return by how much of the account is cash (an all-SPAXX account grows at
	// SPAXX's yield, not at what stocks do).
	let expected = $derived(detail ? expectedReturn(detail.account) : null);
	let rateHint = $derived.by(() => {
		const a = detail?.account;
		if (!a || !expected || a.type === 'high_yield_savings') return undefined;
		const fund = a.cash_fund ?? 'its cash';
		if (expected.steady) return `${fund} yields ${a.cash_yield?.toFixed(2)}% (as an APY) today`;
		if (a.holdings_value > 0 && a.cash_balance > 0)
			return `Cash at ${(a.cash_yield ?? 0).toFixed(2)}% blended with ${MARKET_RETURN}% for what's invested`;
		return undefined;
	});

	let isLiability = $derived(detail?.account.class === 'liability');
	// Positions largest first, then the cash beside them. Cash goes last rather
	// than sorted in so it doesn't take a palette slot from a position.
	let allocation = $derived<Slice[]>(
		holdings
			? [
					...holdings.positions
						.map((p) => ({ label: p.symbol, value: p.market_value }))
						.sort((a, b) => b.value - a.value),
					{ label: 'Cash', value: holdings.cash, color: '#8fa398' }
				]
			: []
	);
	let registerDays = $derived(groupByDate(detail?.transactions ?? [], (t) => t.date));
	let hasFunds = $derived(holdings?.positions.some((p) => p.quote_type === 'MUTUALFUND') ?? false);
</script>

<div class="page">
	<a class="back" href="/accounts">← Accounts</a>

	{#if loading}
		<p class="muted">Loading…</p>
	{:else if error}
		<p class="error-text">{error}</p>
	{:else if detail}
		{@const account = detail.account}
		<div class="card header-card">
			<div>
				<h1>{account.name}</h1>
				<p class="muted">
					{accountKindLabel(account)}
					{#if account.institution_name}· {account.institution_name}{/if}
					{#if account.mask}· {formatCards(account.mask)}{/if}
				</p>
				{#if projects(account.type)}
					<a class="whatif" href="/whatif?account={account.id}">What if…</a>
				{/if}
			</div>
			<div class="balance-block">
				{#if isInvestment && holdings}
					<span class="muted">Total value</span>
					<span class="balance">{formatCurrency(holdings.total_value)}</span>
					{#if holdings.positions.length > 0}
						<span
							class="day-change"
							class:pos={holdings.day_change > 0.004}
							class:neg={holdings.day_change < -0.004}
						>
							{formatSigned(holdings.day_change)}
							{#if holdings.day_change_pct != null}({formatPercent(holdings.day_change_pct, true)}){/if}
							today
						</span>
					{/if}
					<span class="muted small">
						Cash {formatCurrency(holdings.cash)} · Invested {formatCurrency(holdings.holdings_value)}
					</span>
				{:else}
					<span class="muted">{isLiability ? 'Owed' : 'Balance'}</span>
					<span class="balance" class:neg={isLiability && account.balance !== 0}>
						{formatCurrency(isLiability ? Math.abs(account.balance) : account.balance)}
					</span>
					<span class="muted small">
						Started at {formatCurrency(Math.abs(account.starting_balance))} on
						{formatDate(account.starting_balance_date)}
					</span>
				{/if}
			</div>
		</div>

		{#if account.type === 'high_yield_savings'}
			<SavingsRateCard accountId={account.id} />
			<ValueHistoryCard id="account-balance" title="Balance over time" load={history} initialDays={365} />
			{#if inflow != null}
				<GrowthProjectionCard
					id="account-{account.id}"
					kind="savings"
					start={account.balance}
					defaultMonthly={inflow}
					defaultRate={account.apy ?? undefined}
					loadHistory={() => history(365)}
				/>
			{/if}
		{/if}

		{#if isLiability}
			<ValueHistoryCard id="account-owed" title="Owed over time" liability load={history} initialDays={365} />
			{#if inflow != null}
				<PayoffCard
					id="account-{account.id}"
					kind={account.type === 'loan' ? 'loan' : 'credit_card'}
					owed={Math.max(0, -account.balance)}
					defaultPayment={inflow}
					loadHistory={() => history(365)}
				/>
			{/if}
		{/if}

		{#if isInvestment}
			<DividendsCard {accountId} onchange={load} />
		{/if}

		{#if isInvestment && holdings}
			<div class="card">
				<div class="card-header">
					<h2>Holdings</h2>
					<div class="card-actions">
						{#if holdings.positions.length > 0}
							<Button variant="ghost" size="sm" onclick={() => (reconcileOpen = true)}>
								Reconcile
							</Button>
						{/if}
						<Button size="sm" onclick={openNewTrade}>Log trade</Button>
					</div>
				</div>

				{#if holdings.positions.length === 0 && trades.length === 0}
					<p class="muted small">
						Nothing held yet. Log what this account owns — use <strong>Already owned</strong> for
						shares you had before you started tracking it, and <strong>Buy</strong> for new
						purchases.
					</p>
				{:else}
					<HoldingsTable {holdings} cashFund={account.cash_fund} />
				{/if}

				<p class="muted small price-note">
					{#if holdings.as_of}
						Prices as of {formatMarketTime(holdings.as_of)}.
					{/if}
					{#if hasFunds}
						Mutual funds price once a day, after the market closes.
					{/if}
					{#if holdings.seeded}
						Some holdings are valued at the price you logged until a quote comes in.
					{/if}
					{#if holdingsError}
						<span class="error-text">{holdingsError}</span>
					{/if}
				</p>
				{#if holdings.cash < 0}
					<p class="warn small">
						Cash is below zero. If you funded these buys with a transfer, log it from the Transfers
						page.
					</p>
				{/if}
			</div>

			{#if holdings.positions.length > 0}
				<div class="card">
					<h2>Allocation</h2>
					<DonutChart
						slices={allocation}
						legendValue={(s, total) => `${formatCurrency(s.value)} · ${formatPercent(s.value / total)}`}
					/>
				</div>
			{/if}

			<!-- Shown with no trades too: the history is then the cash balance alone.
			     load() unmounts the page while it reloads, so this re-fetches after a trade. -->
			<ValueHistoryCard id="account-value" load={history} />

			{#if inflow != null}
				<GrowthProjectionCard
					id="account-{account.id}"
					kind={account.type === 'retirement' ? 'retirement' : 'investment'}
					start={holdings.total_value}
					defaultMonthly={inflow}
					defaultRate={expected?.rate}
					steady={expected?.steady}
					rateHint={rateHint}
					loadHistory={() => history(0)}
				/>
			{/if}

			{#if trades.length > 0}
				<div class="card">
					<h2>Trades</h2>
					<div class="table-scroll">
						<div class="trades">
							<div class="trade-row head table-head">
								<span>Date</span>
								<span>Trade</span>
								<span class="right">Shares</span>
								<span class="right">Price</span>
								<span class="right">Amount</span>
							</div>
							{#each trades as trade (trade.id)}
								<button class="trade-row clickable" onclick={() => openTrade(trade)}>
									<span class="date">{formatDateShort(trade.trade_date)}</span>
									<span class="desc">
										<span class="name">{TRADE_SIDE_LABELS[trade.side]} {trade.symbol}</span>
										<span class="sub">{trade.security_name ?? ''}</span>
									</span>
									<span class="right num shares">{formatShares(trade.shares)}</span>
									<span class="right num price">{formatPrice(trade.price)}</span>
									<!-- Phone only: date, shares and price on one line under the name. -->
									<span class="terms">
										{formatDateShort(trade.trade_date)} · {formatShares(trade.shares)} @ {formatPrice(trade.price)}
									</span>
									<span class="right num">{formatCurrency(trade.amount)}</span>
								</button>
							{/each}
						</div>
					</div>
				</div>
			{/if}
		{/if}

		{#if isInvestment}
			<SavingsRateCard accountId={account.id} mode="cash" />
		{/if}

		<div class="card">
			<h2>{isInvestment ? 'Cash activity' : 'Register'}</h2>
			{#if editError}
				<p class="error-text">{editError}</p>
			{/if}
			{#if detail.transactions.length === 0}
				<p class="muted small">
					{#if isInvestment}
						No cash has moved yet. Transfers in, cash dividends and buys and sells show up here.
					{:else}
						Nothing logged yet. The balance above is still the starting balance you entered.
					{/if}
				</p>
			{:else}
				<div class="table-scroll">
					<div class="table">
						<div class="head table-head">
							<span>Date</span>
							<span>Description</span>
							<span>Category</span>
							<span class="right">Amount</span>
							<span class="right">{isInvestment ? 'Cash' : 'Balance'}</span>
						</div>
						{#each registerDays as day (day.date)}
							<div class="day-heading">{formatDayHeading(day.date)}</div>
							{#each day.items as transaction (transaction.id)}
								<TransactionRow
									{transaction}
									showAccount={false}
									showRunningBalance={true}
									onedit={isEditable(transaction) ? (t) => editor?.edit(t) : undefined}
								/>
							{/each}
						{/each}
					</div>
				</div>
			{/if}
		</div>

		<TransactionEditor
			bind:this={editor}
			{accounts}
			{categories}
			onsaved={load}
			onerror={(message) => (editError = message)}
		/>

		<CloseAccountCard {account} holdingsValue={holdings?.holdings_value ?? 0} onchanged={load} />

		{#if isInvestment}
			<TradeModal {accountId} trade={editingTrade} bind:open={tradeModalOpen} onsaved={load} />
			{#if holdings}
				<ReconcileModal bind:open={reconcileOpen} {holdings} cashFund={account.cash_fund} />
			{/if}
		{/if}
	{/if}
</div>

<style>
	.back {
		font-size: 0.875rem;
		color: var(--muted);
		text-decoration: none;
		width: fit-content;
	}

	.back:hover {
		color: var(--ink);
	}

	h1 {
		font-size: 1.5rem;
	}

	h2 {
		font-size: 1rem;
		margin-bottom: 1rem;
	}

	.header-card {
		display: flex;
		justify-content: space-between;
		align-items: flex-start;
		gap: 1.5rem;
		flex-wrap: wrap;
	}

	.whatif {
		display: inline-block;
		margin-top: 0.5rem;
		font-size: 0.875rem;
		font-weight: 600;
		color: var(--info);
		text-decoration: none;
	}

	.whatif:hover {
		text-decoration: underline;
	}

	.balance-block {
		display: flex;
		flex-direction: column;
		align-items: flex-end;
		text-align: right;
	}

	.balance {
		font-size: 2rem;
		font-weight: 700;
		font-variant-numeric: tabular-nums;
		line-height: 1.2;
	}

	.small {
		font-size: 0.75rem;
	}

	.card-header {
		display: flex;
		justify-content: space-between;
		align-items: center;
		gap: 1rem;
		margin-bottom: 1rem;
	}

	.card-header h2 {
		margin-bottom: 0;
	}

	.card-actions {
		display: flex;
		gap: 0.25rem;
	}

	.day-change {
		font-size: 0.875rem;
		font-weight: 600;
		font-variant-numeric: tabular-nums;
	}

	.price-note {
		margin-top: 1rem;
	}

	.warn {
		margin-top: 0.5rem;
		color: var(--warn);
		font-weight: 600;
	}

	.trades {
		min-width: 560px;
	}

	.trade-row {
		display: grid;
		grid-template-columns: 80px 1fr 110px 110px 120px;
		gap: 0.5rem;
		padding: 0.75rem 1rem;
		border: none;
		border-bottom: 1px solid var(--line);
		align-items: center;
		width: 100%;
		background: none;
		font: inherit;
		font-size: 0.9rem;
		text-align: left;
		color: inherit;
	}

	.trade-row:last-child {
		border-bottom: none;
	}

	.trade-row.head {
		padding: 0.5rem 1rem;
		background: var(--bg);
		border-radius: var(--radius-sm);
		border-bottom: none;
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}

	.clickable {
		cursor: pointer;
	}

	.clickable:hover,
	.clickable:focus-visible {
		background: var(--surface-2);
		outline: none;
	}

	.date {
		color: var(--muted-light);
		font-size: 0.85rem;
	}

	.desc {
		display: flex;
		flex-direction: column;
		min-width: 0;
	}

	.name {
		font-weight: 500;
	}

	.sub {
		font-size: 0.75rem;
		color: var(--muted-light);
		overflow: hidden;
		text-overflow: ellipsis;
		white-space: nowrap;
	}

	.num {
		font-variant-numeric: tabular-nums;
		font-weight: 600;
	}

	.table-scroll {
		overflow-x: auto;
	}

	.table {
		min-width: 640px;
	}

	.head {
		display: grid;
		grid-template-columns: 80px 1fr 150px 120px 120px;
		gap: 0.5rem;
		padding: 0.5rem 1rem;
		background: var(--bg);
		border-radius: var(--radius-sm);
		font-size: 0.75rem;
		font-weight: 600;
		color: var(--muted);
		text-transform: uppercase;
		letter-spacing: 0.03em;
	}

	.right {
		text-align: right;
	}

	.terms {
		display: none;
	}

	@media (max-width: 639px) {
		h1 {
			font-size: 1.375rem;
		}

		/* The balance sits under the name rather than squeezed beside it. */
		.header-card {
			flex-direction: column;
			gap: 0.75rem;
		}

		.balance-block {
			align-items: flex-start;
			text-align: left;
		}

		.trade-row {
			grid-template-columns: minmax(0, 1fr) auto;
			grid-template-areas:
				'desc amount'
				'terms terms';
			row-gap: 0.125rem;
			padding: 0.625rem 0.25rem;
		}

		.trade-row > .date,
		.trade-row > .shares,
		.trade-row > .price {
			display: none;
		}

		.trade-row > .desc {
			grid-area: desc;
		}

		.trade-row > .num:last-child {
			grid-area: amount;
		}

		.terms {
			display: block;
			grid-area: terms;
			font-size: 0.75rem;
			color: var(--muted-light);
			font-variant-numeric: tabular-nums;
		}
	}
</style>
