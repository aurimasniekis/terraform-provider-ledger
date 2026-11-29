package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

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
		desc: "The alert settings of Ledger: where alerts are delivered, how far ahead a consent expiry is reported and how often alerts are evaluated. Until the alerts feature consumes the group, Ledger reports `apply_state` as `restart_required`.",
		members: []settingsMember{
			mList("channels", "channels", "The channels alerts are delivered through. Sensitive: it names where alert data is sent.", true),
			mNum("consent_horizon_days", "consent_horizon_days", "How many days ahead a consent expiry is reported.", false),
			mDur("interval", "interval", "How often alerts are evaluated.", false),
		},
	},
}

func settingsGroupResources() []func() resource.Resource {
	out := make([]func() resource.Resource, 0, len(settingsSpecs))
	for _, s := range settingsSpecs {
		out = append(out, newSettingsGroupResource(s))
	}
	return out
}
