<script lang="ts" module>
	import type { Transaction } from '$lib/types';

	/** Whether a register row opens a form. Only a dropped balance doesn't:
	 * adjustments can't be edited, only deleted with their account. */
	export function isEditable(transaction: Transaction): boolean {
		switch (transaction.kind) {
			case 'income':
			case 'expense':
			case 'refund':
				return true;
			case 'transfer':
				return !!transaction.transfer_group_id;
			case 'trade':
				return transaction.trade_id != null;
			default:
				return false;
		}
	}
</script>

<script lang="ts">
	import { getTrades, getTransfer } from '$lib/api';
	import type { Account, Category, Trade, Transfer } from '$lib/types';
	import TransactionModal from './TransactionModal.svelte';
	import TransferModal from './TransferModal.svelte';
	import TradeModal from './TradeModal.svelte';

	// Every place a register is listed edits a row the same way: income, expenses
	// and refunds in the transaction form, a transfer in its own form (both legs),
	// and a trade's cash leg in the trade it belongs to.
	let {
		accounts,
		categories,
		onsaved,
		onerror
	}: {
		accounts: Account[];
		categories: Category[];
		onsaved: () => void;
		/** A transfer or trade couldn't be fetched to open its form. */
		onerror?: (message: string) => void;
	} = $props();

	let transactionOpen = $state(false);
	let editing = $state<Transaction | null>(null);

	let transferOpen = $state(false);
	let editingTransfer = $state<Transfer | null>(null);

	let tradeOpen = $state(false);
	let editingTrade = $state<Trade | null>(null);
	let tradeAccountId = $state(0);

	/** Opens the form to log a new income, expense or refund. */
	export function create() {
		editing = null;
		transactionOpen = true;
	}

	export async function edit(transaction: Transaction) {
		if (!isEditable(transaction)) return;
		try {
			if (transaction.kind === 'transfer') {
				editingTransfer = await getTransfer(transaction.transfer_group_id!);
				transferOpen = true;
			} else if (transaction.kind === 'trade') {
				const trade = (await getTrades(transaction.account_id)).find(
					(t) => t.id === transaction.trade_id
				);
				if (!trade) throw new Error('That trade no longer exists');
				tradeAccountId = transaction.account_id;
				editingTrade = trade;
				tradeOpen = true;
			} else {
				editing = transaction;
				transactionOpen = true;
			}
		} catch (e) {
			onerror?.(e instanceof Error ? e.message : 'Could not open that transaction');
		}
	}
</script>

<TransactionModal {accounts} {categories} transaction={editing} bind:open={transactionOpen} {onsaved} />

<TransferModal {accounts} transfer={editingTransfer} bind:open={transferOpen} {onsaved} />

{#if tradeAccountId}
	<TradeModal accountId={tradeAccountId} trade={editingTrade} bind:open={tradeOpen} {onsaved} />
{/if}
