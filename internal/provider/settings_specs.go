package provider

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

// The settings groups of go-ledger ADR-0066 that this provider manages (ADR-0016 of this repository). The member names
// are the API's (the key); Terraform attribute names replace each dot with an underscore. Decision providers and tasks,
// bank applications, consents and rules are objects of their own, not groups, and have their own resources.

func mText(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skString, desc: desc, sensitive: sensitive}
}
func mDur(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skDuration, desc: desc, sensitive: sensitive}
}
func mFlag(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skBool, desc: desc, sensitive: sensitive}
}
func mNum(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skInt, desc: desc, sensitive: sensitive}
}
func mList(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skList, desc: desc, sensitive: sensitive}
}

// mDecimal is a string member that holds an exact decimal: it is never a number type, so no float rounds it.
func mDecimal(attr, key, desc string, sensitive bool, pattern, msg string) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skString, desc: desc, sensitive: sensitive, pattern: regexp.MustCompile(pattern), patternMsg: msg}
}
func noPaddingList(m settingsMember) settingsMember { m.noPadding = true; return m }

// mAmount is an exact decimal of zero or more, compared as a number.
func mAmount(attr, key, desc string, sensitive bool) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skDecimal, desc: desc, sensitive: sensitive, pattern: nonNegDecimalRegexp,
		patternMsg: "must be an exact decimal of zero or more written as a string, for example \"0.50\""}
}
func mEnum(attr, key, desc string, sensitive bool, values ...string) settingsMember {
	return settingsMember{attr: attr, key: key, kind: skString, desc: desc, sensitive: sensitive, oneOf: values}
}

var settingsSpecs = []settingsSpec{
	{
		group: "reporting", grant: "settings", reclassify: true,
		desc: "The reporting settings of Ledger: the time zone that decides which day and month a due date belongs to, and the currency the outlook converts to by default. " +
			"**Changing the time zone reclassifies due dates and monthly views**, so Ledger asks for confirmation: set `reclassify = true` in the same apply. " +
			"The zone captured at Ledger's first start is not a stored value: leaving `timezone` out keeps using it (source `captured`).",
		members: []settingsMember{
			mText("timezone", "timezone", "The IANA time zone of the reporting views, for example `Europe/Vilnius`.", false),
			mText("currency", "currency", "The outlook's default converted currency and the rate refresh target, an ISO 4217 code.", false),
		},
	},
	{
		group: "banking", grant: "settings",
		desc: "The bank-data settings of Ledger: the consent redirect, how long a consent lasts, when data counts as stale and how the background refresh runs. " +
			"The Enable Banking applications themselves (app and developer mode, keys) are not part of this group. Ledger never takes bank credentials.",
		members: []settingsMember{
			mText("redirect_url", "redirect_url", "Where the bank sends the person back after consent.", true),
			mDur("consent_ttl", "consent_ttl", "How long a bank consent is requested for.", false),
			mDur("stale_after", "stale_after", "How old bank data may be before Ledger shows it as stale.", false),
			mFlag("refresh_enabled", "refresh.enabled", "Whether the background refresh runs.", false),
			mDur("refresh_interval", "refresh.interval", "The time between background refreshes.", false),
			mDur("refresh_request_cooldown", "refresh.request_cooldown", "The minimum time between two refreshes asked for by a person.", false),
			mDur("refresh_max_backoff", "refresh.max_backoff", "The longest wait between retries after a failed refresh.", false),
			mText("enable_banking_base_url", "enable_banking.base_url", "The shared default API address of the Enable Banking applications.", true),
		},
	},
	{
		group: "rates", grant: "settings",
		desc: "The currency-rate settings of Ledger: the rate provider, how often rates are refreshed and when they count as stale.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether rates are fetched.", false),
			mText("base_url", "base_url", "The address of the rate provider.", true),
			mText("source", "source", "The rate source the provider is asked for.", false),
			mDur("refresh_interval", "refresh_interval", "The time between rate refreshes.", false),
			mDur("stale_after", "stale_after", "How old a rate may be before Ledger shows it as stale.", false),
			mDur("timeout", "timeout", "The time one request to the rate provider may take.", false),
		},
	},
	{
		group: "merchant_enrichment", grant: "integrations",
		desc: "The remote merchant-enrichment source of Ledger. Every member of this group is sensitive: it decides what merchant text leaves the process. " +
			"The key is write-only: use `api_key_wo` and `api_key_wo_version`.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether the remote source is asked.", true),
			mText("url", "url", "The address of the remote merchant service.", true),
			mText("country", "country", "The country passed to the remote service.", true),
			mDur("timeout", "timeout", "The time one request to the remote service may take.", true),
			mText("attribution", "attribution", "The attribution text shown with data from the remote service.", true),
			mFlag("store_logo_ref", "store_logo_ref", "Whether a logo reference from the remote service is kept.", true),
			mDur("retention", "retention", "How long remote answers are kept.", true),
		},
		secrets: []settingsSecret{{name: "api_key", desc: "The API key of the remote merchant service, sent only to that service."}},
	},
	{
		group: "auth", grant: "settings",
		desc: "The sign-in policy of Ledger: password rules, session lifetimes, sign-in limits and required two-factor. Every member is sensitive. " +
			"Turning password sign-in off is accepted only while single sign-on is usable by the caller (Ledger checks that before it commits). " +
			"These settings apply from the next request; a shorter absolute timeout ends older sessions.",
		members: []settingsMember{
			mFlag("password_enabled", "password.enabled", "Whether password sign-in is on.", true),
			mNum("password_min_length", "password.min_length", "The minimum password length in bytes.", true),
			mDur("session_idle_timeout", "session.idle_timeout", "How long a session may stay unused.", true),
			mDur("session_absolute_timeout", "session.absolute_timeout", "The longest a session lasts.", true),
			mDur("session_reauth_window", "session.reauth_window", "How recent a sign-in must be for a sensitive action.", true),
			mNum("sign_in_account_max_failures", "sign_in.account_max_failures", "Failed sign-ins per account before it is limited.", true),
			mNum("sign_in_address_max_failures", "sign_in.address_max_failures", "Failed sign-ins per client address before it is limited.", true),
			mDur("sign_in_window", "sign_in.window", "The window the failed sign-ins are counted in.", true),
			mDur("sign_in_device_cookie_ttl", "sign_in.device_cookie_ttl", "How long a remembered device lasts.", true),
			mFlag("require_2fa", "require_2fa", "Whether every user needs two-factor.", true),
		},
	},
	{
		group: "oidc", grant: "settings",
		desc: "The single sign-on (OpenID Connect) provider of Ledger. Every member is sensitive. The client secret is write-only: use `client_secret_wo` and `client_secret_wo_version`. " +
			"While password sign-in is off, Ledger refuses a change of the client credentials (`passwords_required_for_credential_change`) and checks that single sign-on stays usable; " +
			"rotate credentials by turning password sign-in on first, in a separate apply.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether single sign-on is on.", true),
			mText("name", "name", "The provider's display name on the sign-in page.", true),
			mText("issuer", "issuer", "The issuer URL of the provider.", true),
			mText("client_id", "client_id", "The client identifier registered with the provider.", true),
			mText("redirect_url", "redirect_url", "The redirect URL registered with the provider.", true),
			mList("scopes", "scopes", "The scopes requested.", true),
			mFlag("require_2fa", "require_2fa", "Whether Ledger asks for its own two-factor after single sign-on.", true),
			mDur("clock_skew", "clock_skew", "The clock difference tolerated when checking tokens.", true),
			mFlag("provisioning_enabled", "provisioning.enabled", "Whether an unknown identity gets a new account.", true),
			mEnum("provisioning_role", "provisioning.role", "The role of a newly provisioned account.", true, "administrator", "read-only"),
		},
		secrets: []settingsSecret{{name: "client_secret", desc: "The OIDC client secret."}},
	},
	{
		group: "pulse", grant: "integrations",
		desc: "Publishing of Ledger's events to a Pulse server. Every member is sensitive. The credentials (the content of the Pulse `.creds` file) are write-only: use `creds_wo` and `creds_wo_version`. " +
			"A change reconnects the publisher at once.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether events are published.", true),
			mText("url", "url", "The address of the Pulse server.", true),
			mText("source", "source", "The event source name.", true),
			mText("name", "name", "The connection name.", true),
			{attr: "ca_pem", key: "ca_pem", kind: skText, sensitive: true, desc: "PEM text of an extra certificate authority to trust for the Pulse server (a public certificate, so it is stored in state)."},
		},
		secrets: []settingsSecret{{name: "creds", desc: "The content of the Pulse `.creds` file."}},
	},
	{
		group: "mcp", grant: "settings",
		desc: "The Model Context Protocol endpoint of Ledger: whether it is on and its rate and size limits.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether the endpoint is on.", false),
			mNum("requests_per_minute", "requests_per_minute", "The sustained request rate allowed.", false),
			mNum("burst", "burst", "The burst size allowed.", false),
			mNum("max_request_bytes", "max_request_bytes", "The largest request body accepted, in bytes.", false),
		},
	},
	{
		group: "logging", grant: "settings",
		desc: "The runtime log level of Ledger. The log format is a deployment setting (see the `ledger_deployment_settings` data source).",
		members: []settingsMember{
			mEnum("level", "level", "The log level.", false, "debug", "info", "warn", "error"),
		},
	},
	{
		group: "alerts", grant: "settings",
		desc: "The alert settings of Ledger: where alerts are delivered, how far ahead a consent expiry is reported and how often alerts are evaluated. Each kind of alert has settings of its own (`ledger_settings_alert_kind`).",
		members: []settingsMember{
			mList("channels", "channels", "The channels alerts are delivered through. Sensitive: it names where alert data is sent.", true),
			mNum("consent_horizon_days", "consent_horizon_days", "How many days ahead a consent expiry is reported.", false),
			mDur("interval", "interval", "How often alerts are evaluated.", false),
		},
	},
	{
		group: "jobs", grant: "settings", newer: true,
		desc: "The background-job settings of Ledger: how long the history of job runs is kept.",
		members: []settingsMember{
			mDur("retention", "retention", "How long runs and their log lines are kept.", false),
		},
	},
	{
		group: "assistant", grant: "integrations", newer: true,
		desc: "The assistant of Ledger (go-ledger ADR-0122), which reads transactions with Claude. It **sends data out and costs money**, so every member is sensitive. " +
			"Switching it on here sends nothing until consent is recorded in Ledger itself, which this provider does not do. The API key is write-only: use `api_key_wo` and `api_key_wo_version`. " +
			"A long-term Claude token is a deployment setting of the host and cannot be set through the API.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether the assistant is on.", true),
			mEnum("credential", "credential", "Which credential is used: the API key, or the token set on the host.", true, "api_key", "oauth_token"),
			mText("model", "model", "The model identifier.", true),
			mEnum("schedule", "schedule", "When it reads new transactions.", true, "after_refresh", "on_request"),
			mFlag("send_counterparty", "send_counterparty", "Whether the name of the other party is sent.", true),
			mFlag("skip_transfers", "skip_transfers", "Whether transfers are kept from being sent.", true),
			mFlag("allow_titles", "allow.titles", "Whether it may write titles.", true),
			mFlag("allow_categories", "allow.categories", "Whether it may set categories.", true),
			mFlag("allow_new_labels", "allow.new_labels", "Whether it may create labels.", true),
			mFlag("allow_merchants", "allow.merchants", "Whether it may name and create merchants.", true),
			mFlag("allow_commitments", "allow.commitments", "Whether it may suggest commitments.", true),
			mNum("limits_batch", "limits.batch", "The most transactions in one session.", true),
			mNum("limits_turns", "limits.turns", "The most turns in one session.", true),
			mDur("limits_session_time", "limits.session_time", "The longest one session runs.", true),
			mAmount("limits_session_cost", "limits.session_cost", "The most one session may cost, in US dollars.", true),
			mNum("limits_daily", "limits.daily", "The most transactions read in one day.", true),
			mAmount("limits_monthly_cost", "limits.monthly_cost", "The most a calendar month may cost, in US dollars.", true),
		},
		secrets: []settingsSecret{{name: "api_key", desc: "The Anthropic API key, passed only to the assistant's program."}},
	},
	{
		group: "learning", grant: "settings", newer: true,
		desc: "What Ledger does with a choice you make: make a sorting rule at once, ask first, or neither (go-ledger ADR-0123).",
		members: []settingsMember{
			mEnum("mode", "mode", "`automatic` makes the rule at once, `ask` proposes it, `off` does neither.", false, "automatic", "ask", "off"),
		},
	},
	{
		group: "appearance", grant: "settings", newer: true,
		desc: "How Ledger looks to the people who use it.",
		members: []settingsMember{
			mFlag("icons", "icons", "Whether icons are loaded from the public icon service; while off the browser never contacts it.", false),
		},
	},
	{
		group: "logos", grant: "integrations", newer: true,
		desc: "Company logos from logo.dev. Ledger sends a merchant's website to logo.dev and keeps the picture. The secret key is write-only: use `api_key_wo` and `api_key_wo_version`.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Whether logos are fetched.", true),
		},
		secrets: []settingsSecret{{name: "api_key", desc: "The secret key of a logo.dev account, sent only to logo.dev."}},
	},
}

// alertKindMembers says which value of its own each alert kind has, if any (go-ledger ADR-0125).
var alertKindMembers = map[string][]string{
	"consent_expiring": {"days"}, "commitment_amount_changed": nil, "unmatched_overdue": {"days"}, "commitment_due_soon": {"days"},
	"bank_refresh_failing": {"hours"}, "budget_near": {"percent"}, "budget_over": nil, "unusual_payment": {"times"},
	"recurring_found": nil, "contract_ending": {"days"}, "assistant_stopped": nil, "low_balance": {"amount", "currency"},
	"charged_twice": {"days"}, "job_failing": {"times"}, "income_late": {"days"}, "income_different": {"percent"},
}

// validateAlertKind refuses a value that the kind does not have.
func validateAlertKind(name string, written map[string]bool, diags *diag.Diagnostics) {
	own, ok := alertKindMembers[name]
	if !ok {
		return
	}
	for _, a := range []string{"days", "hours", "percent", "times", "amount", "currency"} {
		if written[a] && !slices.Contains(own, a) {
			has := "no value of its own"
			if len(own) > 0 {
				has = strings.Join(own, " and ")
			}
			diags.AddAttributeError(path.Root(a), "Not a setting of this kind", fmt.Sprintf("The alert kind %s has no %s; it has %s.", name, a, has))
		}
	}
}

var alertKindSpec = settingsSpec{
	object: "settings_alert_kind", group: "alert_kinds", groupPrefix: client.SettingsAlertKindPrefix, grant: "settings", newer: true,
	names: client.AlertKindNames, validate: validateAlertKind,
	desc: "The settings of one **kind of alert** (go-ledger ADR-0125): whether it is raised, whether it is also sent to Pulse, and the one value some kinds have: " +
		"`days` for consent_expiring, unmatched_overdue, commitment_due_soon, contract_ending, charged_twice and income_late (1 to 30); `hours` for bank_refresh_failing; " +
		"`percent` for budget_near and income_different (1 to 100); `times` for unusual_payment and job_failing; `amount` and `currency` for low_balance; none for the others.",
	members: []settingsMember{
		mFlag("enabled", "enabled", "Whether the kind is raised. Switching it off resolves its open alerts at the next check.", false),
		mEnum("pulse", "pulse", "Whether a new alert is also sent to Pulse; `default` follows `channels` of `ledger_settings_alerts`.", true, "default", "on", "off"),
		mNum("days", "days", "A number of days. For consent_expiring, 0 follows `consent_horizon_days`.", false),
		mNum("hours", "hours", "A number of hours.", false),
		mNum("percent", "percent", "A percentage.", false),
		mNum("times", "times", "A multiple, or a number of failures in a row.", false),
		mAmount("amount", "amount", "The balance below which the alert is raised.", false),
		{attr: "currency", key: "currency", kind: skString, desc: "The ISO 4217 currency of `amount`.", pattern: currencyRegexp, patternMsg: "must be an ISO 4217 currency code of three upper-case letters"},
	},
}

func settingsGroupResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(settingsSpecs))
	for _, s := range settingsSpecs {
		out = append(out, newSettingsGroupResource(s))
	}
	return append(out, newSettingsGroupResource(alertKindSpec))
}

// The decision providers and tasks (ADR-0017 of this repository; go-ledger ADR-0060 and ADR-0066). Every member of both
// is a sensitive write (ADR-0066 point 19): the root token of the root account is needed.
var decisionSpecs = []settingsSpec{
	{
		object: "decision_provider", grant: "integrations", names: client.DecisionProviderNames,
		desc: "The settings of one **decision provider**: a remote model service that Ledger may ask for suggestions (an optional adapter, ADR-0060 of go-ledger). " +
			"A provider is never contacted until a decision task uses it **and** a consent for that provider and purpose is recorded (see `ledger_decision_consent`). " +
			"The API key is write-only: use `api_key_wo` and `api_key_wo_version`; it is sealed by Ledger with its key-encryption key and never returned.",
		members: []settingsMember{
			mList("allowed_upstreams", "allowed_upstreams", "OpenRouter only: the upstream providers OpenRouter may forward to. Empty means no task may use OpenRouter.", true),
		},
		secrets: []settingsSecret{{name: "api_key", desc: "The API key of the provider, sent only to that provider."}},
	},
	{
		object: "decision_task", grant: "integrations", names: client.DecisionTaskNames, effective: true,
		desc: "The settings of one **decision task**: what Ledger may ask a provider for (categorisation, label suggestions, alerts text, payment matching). " +
			"Everything is off by default; an enabled task needs a provider, a model and the provider's key, and nothing is sent until a consent for the provider and purpose is recorded (see `ledger_decision_consent`). " +
			"Ledger validates the whole configuration with the ADR-0060 rules (for example `auto_apply` is for categorisation only, and iban, account_number, counterparty_name and balance are never allowed in `fields`). " +
			"A model suggestion is never a bank fact, an assignment, a match or a payment.",
		members: []settingsMember{
			mFlag("enabled", "enabled", "Ask the provider for suggestions for this task.", true),
			mEnum("decision_provider", "provider", "The decision provider of the task. Required when the task is enabled.", true, client.DecisionProviderNames...),
			mText("model", "model", "The model identifier at the provider. Required when the task is enabled.", true),
			mEnum("capability", "capability", "The capability the task needs. Empty means the task's own; any other value than the task's is refused.", true, "decide", "generate"),
			mDur("timeout", "timeout", "The time limit for one run on one provider, retries included (1s to 2m).", true),
			mNum("monthly_requests", "monthly_requests", "The most requests per calendar month (UTC), every attempt counted (1 to 1000000).", true),
			mNum("retries", "retries", "Retries of a request the provider refused before generating anything (0 to 2).", true),
			mFlag("auto_apply", "auto_apply", "Mark suggestions for automatic application instead of review. Allowed for the categorisation task only.", true),
			mDecimal("auto_apply_min_confidence", "auto_apply_min_confidence",
				"The minimum confidence for automatic application (default `0.90` when not set): an exact decimal string above 0 and at most 1 with up to 6 decimals, such as `0.85`. "+
					"With `auto_apply` on, a suggestion is applied automatically only when it has a choice and its confidence is at least this floor; otherwise it waits for review. "+
					"It is a string (quote it: Terraform would turn an unquoted number into text through a float), compared exactly by Ledger. Leaving it out keeps Ledger's value (the default unless configured elsewhere); the `ledger_decision_task` data source shows the effective value. "+
					"It has no effect for tasks that do not allow `auto_apply`.",
				true, `^(0\.([1-9][0-9]{0,5}|0[1-9][0-9]{0,4}|00[1-9][0-9]{0,3}|0{3}[1-9][0-9]{0,2}|0{4}[1-9][0-9]?|0{5}[1-9])|1(\.0{1,6})?)$`, "must be an exact decimal above 0 and at most 1 with up to 6 decimals, such as \"0.90\" (a string, not a number)"),
			noPaddingList(mList("fields", "fields", "The fields the task may send to its provider, from description, amount, currency, booking_date, merchant_name and candidate_names. Empty means the provider's default; see `effective_fields` for what is sent. An entry must not have leading or trailing whitespace.", true)),
			mList("fallback", "fallback", "Explicit fallback routes, `provider:model` entries tried in order only after an outage. Empty means no fallback; each needs its own consent and key.", true),
		},
	},
}

func decisionObjectResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(decisionSpecs))
	for _, s := range decisionSpecs {
		out = append(out, newSettingsGroupResource(s))
	}
	return out
}
