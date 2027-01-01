package provider

import (
	"slices"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The read-only views added after the first release: what needs attention, money in and out, payment match counts,
// in-app alerts and model suggestions (ADR-0021). The last two are read here and decided on in Ledger.

func modelRef(d string) node {
	return obj(d, f("provider", rstr("The model provider.")), f("model", rstr("The model.")), f("label", rstr("provider/model, the text to show after \"suggested by\".")))
}

// alertStateNote is the state note of the alert data sources: an alert can quote what the bank reported.
const alertStateNote = " A `commitment_amount_changed` alert carries the amount of the matched bank payment in `facts` and `message`. " +
	"That is a bank-sourced fact, copied into the Terraform state, so protect the state accordingly. The newer kinds that quote a balance or bank amounts " +
	"leave `facts`, `message` and `model_text` null unless `include_bank_amounts` is true."

// bankAmountKinds are the alert kinds added since Ledger 0.1.8 whose facts and wording quote bank amounts: a balance, a
// payment, what was spent, or (0.1.9) what of a salary came in. commitment_amount_changed is older and stays as it was, so that an existing state does not change.
var bankAmountKinds = []string{"low_balance", "unusual_payment", "charged_twice", "budget_near", "budget_over", "recurring_found", "income_late", "income_different"}

func redactAlert(a map[string]any) {
	if kind, _ := a["kind"].(string); slices.Contains(bankAmountKinds, kind) {
		delete(a, "facts")
		delete(a, "message")
		delete(a, "model_text")
	}
}

func alertNode() node {
	return obj("An alert Ledger raised itself. message is Ledger's own wording; model_text is optional wording a model wrote, never a replacement.",
		f("id", rstr("The alert identifier.")), f("kind", rstr(codeList(client.AlertKindNames)+" (a Ledger up to 0.1.7 has only the first three, and income_late and income_different need 0.1.9).")),
		f("object_type", rstr("bank_connection, bank_account, commitment, occurrence, commitment_proposal, budget, merchant, transaction, expected_income or job.")), f("object_id", rstr("The object it is about.")),
		f("facts", rawJSON("The exact values behind the alert, as text with their currencies, as the API's JSON object.")),
		f("message", rstr("Ledger's wording of the facts.")),
		f("model_text", obj("Wording a model wrote, or null.", f("text", rstr("The wording.")), f("provider", rstr("The model provider.")), f("model", rstr("The model.")),
			f("label", rstr("provider/model.")), f("provenance", rstr("Who said it.")))),
		f("state", rstr("open, dismissed or resolved.")), f("created_at", rstr("When it was raised (RFC 3339, UTC).")),
		f("closed_at", rstr("When it was closed, or null.")), f("version", integer("The version.")))
}

func suggestionNode() node {
	return obj("A model suggestion. It is never a bank fact, a match or a payment, and assigns nothing until it is accepted or applied automatically.",
		f("id", rstr("The suggestion identifier.")), f("task", rstr("categorisation or label_suggestion.")),
		f("object_type", rstr("transaction, commitment, account or merchant.")), f("object_id", rstr("The object it is about.")),
		f("state", rstr("pending, accepted, rejected, superseded or reverted.")),
		f("suggested_by", modelRef("The model that said it.")), f("provenance", rstr("The provenance text.")),
		f("response_id", rstr("The provider's response identifier, or null.")),
		f("decision", obj("The model's validated answer.",
			f("choice", rstr("The category chosen, or null.")), f("choices", list("The labels chosen.", rstr(""))),
			f("confidence", rstr("The model's own confidence, a decimal string from 0 to 1, or null. It is not proof of anything.")))),
		f("auto_apply", rbool("Whether it was applied automatically.")), f("auto_apply_floor", rstr("The minimum confidence for that, or null.")),
		f("auto_apply_blocked", rbool("Whether the confidence was below the floor.")),
		f("reversal", obj("Who took an applied suggestion back, or null.", f("by", matchActor("Who.")), f("at", rstr("When.")))),
		f("created_at", rstr("When it was made (RFC 3339, UTC).")), f("decided_at", rstr("When it was decided, or null.")), f("version", integer("The version.")))
}

func flowNode(d string, more ...field) node {
	return obj(d, append([]field{f("count", integer("Transactions.")), f("money_in", money("Money in.")), f("money_out", money("Money out, as a positive amount."))}, more...)...)
}

func weekNode() node {
	return obj("A Monday-start week, cut at the ends of the span.", f("from", rstr("First day.")), f("to", rstr("Last day.")),
		f("count", integer("Transactions.")), f("money_in", money("Money in.")), f("money_out", money("Money out.")))
}

func spanNode(d string) node {
	return obj(d, f("from", rstr("First day.")), f("to", rstr("Last day, inclusive.")))
}

func pairSide(d string) node {
	return obj(d, f("transaction_id", rstr("The transaction.")), f("account_id", rstr("The account.")), f("date", rstr("Its date.")))
}

var reviewReports = []report{
	{
		typeName: "attention", path: "/attention",
		desc: derivedNote + "Counts of what needs your attention. A part is **null when the token lacks its grant**, which is not zero. " +
			"It is never a statement of money that is safe to spend. Needs at least one of the `commitments:read`, `decisions:read` and `connections:read` grants. " +
			"As with the outlook, Ledger creates the occurrences it needs while answering.",
		out: []field{
			f("as_of", rstr("Today in the reporting time zone.")),
			f("matches", obj("Payment matches (commitments:read), or null. suggested and needs_review overlap; to_review is their union.",
				f("suggested", integer("Awaiting a decision.")), f("needs_review", integer("Open matches whose bank transaction can no longer back them.")),
				f("to_review", integer("Matches to review, each once.")))),
			f("suggestions_pending", integer("Pending model suggestions (decisions:read), or null.")),
			f("assistant_questions", integer("Open questions of the assistant (sorting:read), or null; null from a Ledger up to 0.1.7.")),
			f("alerts_open", list("Open alerts per kind (decisions:read), kinds with none left out; or null.", obj("", f("kind", rstr("The kind.")), f("count", integer("Open alerts."))))),
			f("connections", obj("Bank connections (connections:read), or null.", f("needs_action", integer("Failed or needing a reconnect.")), f("consent_expiring", integer("Consent ending soon.")))),
			f("unmatched_outgoing", obj("Booked outgoing transactions without an open payment match, or null. Not a statement that a payment is missing.",
				f("count", integer("Transactions.")), f("since", rstr("The first day counted.")))),
			f("overdue", list("Overdue per currency, never added across currencies; or null.", obj("",
				f("currency", rstr("The currency.")), f("count", integer("Overdue occurrences.")), f("amount", money("The overdue amount."))))),
		},
	},
	{
		typeName: "cash_flow", path: "/cash-flow",
		desc: derivedNote + "Money in and money out of one month per currency, from the booked bank transactions as imported, never converted and never added across currencies. " +
			"It is a record, **never money that is safe to spend**. Needs the `connections:read` grant. " +
			"The amounts are bank-sourced facts and are copied into the Terraform state, so protect the state accordingly.",
		inputs: []input{monthIn("month", "month", false, "The month, YYYY-MM; the current month when unset.")},
		out: []field{
			f("as_of", rstr("The date it was computed for.")), f("partial_month", rbool("True for the current month, counted through as_of.")),
			f("period", spanNode("The days counted.")), f("compare_to", spanNode("The days of the previous month compared with.")),
			f("transfer_detection", obj("Whether own transfers are recognised.", f("automatic", rbool("Whether own transfers are left out without a mark: true from Ledger 0.1.8, which leaves out both sides of a pair whose kind is own_transfer and whose other side is found in another account; false with Ledger 0.1.7 or older.")), f("note", rstr("What that means.")))),
			f("notice", rstr("The server's own caution.")),
			f("currencies", list("One entry per currency.", obj("",
				f("currency", rstr("The currency of every amount in this entry.")), f("money_in", money("Money in.")), f("money_out", money("Money out, as a positive amount.")),
				f("transaction_count", integer("Transactions counted.")),
				f("previous_money_in", money("Money in of the compared span.")), f("previous_money_out", money("Money out of the compared span.")),
				f("previous_transaction_count", integer("Transactions of the compared span.")),
				f("weekly", list("The period by week.", weekNode())), f("previous_weekly", list("The compared span by week.", weekNode())),
				f("own_transfers_excluded", flowNode("Transactions left out of the figures as own transfers: marked by you, or, from Ledger 0.1.8, both sides of a pair the kind and the pairing show.")),
				f("possible_own_transfers", flowNode("Transactions that may be own transfers; they still count. From Ledger 0.1.8 they have only one of the two proofs, or a pair found by the pairing alone.",
					f("pairs", list("The pairs.", obj("", f("amount", money("The amount.")), f("out", pairSide("The outgoing side.")), f("in", pairSide("The incoming side."))))))),
				f("excluded", obj("Transactions of the period that do not count, by reason.", f("pending", integer("Pending.")), f("cancelled", integer("Cancelled.")),
					f("other", integer("Other status.")), f("superseded", integer("Superseded.")), f("no_longer_reported", integer("No longer reported.")))),
				f("coverage", obj("How complete the figures can be.", f("accounts", integer("Accounts.")), f("stale_accounts", integer("Stale accounts.")),
					f("accounts_without_counterparty_ids", integer("Accounts without counterparty identifiers.")),
					f("history_starts_after_month_start", integer("Accounts whose history starts after the month start.")),
					f("history_starts_after_compare_start", integer("The same for the compared span."))))))),
		},
	},
	{
		typeName: "payment_match_counts", path: "/payment-matches/counts",
		desc: derivedNote + "Exact counts of payment matches per review segment. They say what to look at, they are not amounts. Needs the `commitments:read` grant.",
		out: []field{
			f("to_review", integer("Suggested matches plus confirmed ones that need review, each once.")),
			f("confirmed", integer("Confirmed matches, those needing review included.")), f("closed", integer("Rejected and reversed matches.")),
		},
	},
	{
		typeName: "alerts", path: "/alerts", paged: true,
		desc: "In-app alerts, oldest first. Dismissing one is your decision in Ledger. Needs the `decisions:read` grant." + alertStateNote,
		inputs: []input{
			{name: "state", param: "state", kind: inStrList, desc: "Only these states: open, dismissed or resolved."},
			{name: "kind", param: "kind", kind: inStrList, desc: "Only these kinds."},
			sIn("object_type", "object_type", "Only alerts about this kind of object."), sIn("object_id", "object_id", "Only alerts about this object."),
		},
		items: alertNode(), bankAmounts: redactAlert,
	},
	{
		typeName: "alert", path: "/alerts/{id}",
		desc:   "One in-app alert. Needs the `decisions:read` grant." + alertStateNote,
		inputs: []input{{name: "id", required: true, isID: true, desc: "The alert identifier (a ULID)."}},
		out:    without(alertNode().fields, "id"), bankAmounts: redactAlert,
	},
	{
		typeName: "suggestions", path: "/suggestions", paged: true,
		desc: "Model suggestions, oldest first. Accepting, correcting, rejecting and reverting one are your decisions in Ledger. Needs the `decisions:read` grant.",
		inputs: []input{
			{name: "state", param: "state", kind: inStrList, desc: "Only these states: pending, accepted, rejected, superseded or reverted."},
			{name: "task", param: "task", kind: inStrList, desc: "Only these tasks: categorisation or label_suggestion."},
			sIn("object_type", "object_type", "Only suggestions about this kind of object."), idIn("object_id", "object_id", "Only suggestions about this object."),
		},
		items: suggestionNode(),
	},
	{
		typeName: "suggestion", path: "/suggestions/{id}",
		desc:   "One model suggestion. Needs the `decisions:read` grant.",
		inputs: []input{{name: "id", required: true, isID: true, desc: "The suggestion identifier (a ULID)."}},
		out:    without(suggestionNode().fields, "id"),
	},
}
