package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/hashicorp/terraform-plugin-framework-validators/int64validator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/aurimasniekis/terraform-provider-ledger/internal/client"
)

var (
	_ resource.Resource                = (*bankApplicationResource)(nil)
	_ resource.ResourceWithConfigure   = (*bankApplicationResource)(nil)
	_ resource.ResourceWithImportState = (*bankApplicationResource)(nil)
)

var bankApplicationNameRegexp = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")

// bankApplicationResource manages an Enable Banking application that Ledger stores (go-ledger ADR-0066 S7, ADR-0018 of
// this provider). It is addressed by name; the private key is write-only.
type bankApplicationResource struct{ client *client.Client }

// NewBankApplicationResource is the resource constructor.
func NewBankApplicationResource() resource.Resource { return &bankApplicationResource{} }

type bankApplicationResourceModel struct {
	ID                  types.String `tfsdk:"id"`
	Name                types.String `tfsdk:"name"`
	Provider            types.String `tfsdk:"provider_name"`
	Mode                types.String `tfsdk:"mode"`
	Environment         types.String `tfsdk:"environment"`
	AppID               types.String `tfsdk:"app_id"`
	BaseURL             types.String `tfsdk:"base_url"`
	Enabled             types.Bool   `tfsdk:"enabled"`
	PrivateKeyWO        types.String `tfsdk:"private_key_wo"`
	PrivateKeyWOVersion types.Int64  `tfsdk:"private_key_wo_version"`
	PublicKeySHA256     types.String `tfsdk:"public_key_sha256"`
	PrivateKeySet       types.Bool   `tfsdk:"private_key_set"`
	PrivateKeySetAt     types.String `tfsdk:"private_key_set_at"`
	PrivateKeyState     types.String `tfsdk:"private_key_state"`
	Source              types.String `tfsdk:"source"`
	AccountAccess       types.String `tfsdk:"account_access"`
	ApplyState          types.String `tfsdk:"apply_state"`
	ApplyStateCode      types.String `tfsdk:"apply_state_code"`
	ApplyStateAt        types.String `tfsdk:"apply_state_at"`
	Version             types.Int64  `tfsdk:"version"`
	CreatedAt           types.String `tfsdk:"created_at"`
	UpdatedAt           types.String `tfsdk:"updated_at"`
}

// bankApplicationFrom maps an API application to state. keyVersion is carried over from the prior state or plan: the
// write-only key and its version are not something Ledger reports.
func bankApplicationFrom(a client.BankApplication, keyVersion types.Int64) bankApplicationResourceModel {
	m := bankApplicationResourceModel{
		ID: strOrNull(a.ID), Name: types.StringValue(a.Name), Provider: types.StringValue(a.Provider), Mode: types.StringValue(a.Mode),
		Environment: types.StringValue(a.Environment), AppID: strOrNull(a.AppID), BaseURL: strOrNull(a.BaseURL), Enabled: types.BoolValue(a.Enabled),
		PrivateKeyWO: types.StringNull(), PrivateKeyWOVersion: keyVersion, PublicKeySHA256: types.StringValue(a.PublicKeySHA256),
		PrivateKeySet: types.BoolValue(a.PrivateKeySet), PrivateKeySetAt: strOrNull(a.PrivateKeySetAt), PrivateKeyState: strOrNull(a.PrivateKeyState),
		Source: types.StringValue(a.Source), AccountAccess: types.StringValue(a.AccountAccess),
		ApplyState: types.StringValue(a.ApplyState.State), ApplyStateAt: strOrNull(a.ApplyState.At),
		ApplyStateCode: types.StringNull(), Version: types.Int64Null(), CreatedAt: strOrNull(a.CreatedAt), UpdatedAt: strOrNull(a.UpdatedAt),
	}
	if a.ApplyState.Code != "" {
		m.ApplyStateCode = types.StringValue(a.ApplyState.Code)
	}
	if a.Version != nil {
		m.Version = types.Int64Value(*a.Version)
	}
	return m
}

// keyAttrsUnlessReplaced keeps a computed attribute that derives from the private key (its fingerprint, when it was
// set) in the plan until the key version changes: only a new key moves them.
type keyAttrsUnlessReplaced struct{}

func (keyAttrsUnlessReplaced) Description(context.Context) string {
	return "Keeps the known value until private_key_wo_version changes."
}
func (m keyAttrsUnlessReplaced) MarkdownDescription(ctx context.Context) string {
	return m.Description(ctx)
}
func (keyAttrsUnlessReplaced) PlanModifyString(ctx context.Context, req planmodifier.StringRequest, resp *planmodifier.StringResponse) {
	if req.State.Raw.IsNull() || !req.PlanValue.IsUnknown() {
		return
	}
	var cur, prior types.Int64
	resp.Diagnostics.Append(req.Plan.GetAttribute(ctx, path.Root("private_key_wo_version"), &cur)...)
	resp.Diagnostics.Append(req.State.GetAttribute(ctx, path.Root("private_key_wo_version"), &prior)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A null planned version (removed from the configuration) leaves the key as it is: unchanged.
	if cur.IsNull() || cur.Equal(prior) {
		resp.PlanValue = req.StateValue
	}
}

const bankApplicationNote = "A write needs the grant **integrations:write** and is a sensitive write: with an API token it needs **the root token of the root account**. " +
	"Reads (the resource's refresh, the data source) need only connections:read."

func (r *bankApplicationResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_bank_application"
}

func (r *bankApplicationResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	computedFixed := []planmodifier.String{stringplanmodifier.UseStateForUnknown()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "An Enable Banking application that Ledger stores and uses to start bank connections, written through the Management API. " +
			"It is addressed by **name** (connections record the name); the identifier is a ULID.\n\n" +
			bankApplicationNote + "\n\n" +
			"**The private key is write-only** (`private_key_wo`, Terraform 1.11 or later): it is sent when the application is created and when `private_key_wo_version` is raised, " +
			"and it never reaches the plan or the state. Ledger seals it and reports only that it is set, with the SHA-256 fingerprint of the public key (`public_key_sha256`) " +
			"to compare with the Enable Banking Control Panel. A key can be replaced, not removed (delete the application instead). " +
			"Replacing the key keeps the application, its id and its connections, but whether Enable Banking still accepts existing sessions after a key change (the new public key must also be registered at the provider) is **unverified**: check a refresh of the connections after rotating the key, and reconnect if it fails.\n\n" +
			"**Applications configured on the Ledger host are read-only.** The two slots Ledger's own configuration can enable (`app` and `developer`) appear in " +
			"`data.ledger_bank_applications` with `source = \"config\"`. This resource cannot manage them: Ledger refuses a write with `setting_pinned`, and a stored application cannot take their name (`conflict`). " +
			"Importing one is refused.\n\n" +
			"**Identity is frozen while connections exist.** A connection records the application's name, mode, environment and account access. While any connection records the application, " +
			"`name`, `mode`, `environment` and `app_id` cannot change and the application cannot be destroyed (Ledger answers 409 `conflict`); disable it (`enabled = false`) instead. " +
			"The provider does not use replacement for these: a replacement would delete the application and its key, which Ledger refuses with connections, and with none the change is allowed in place. " +
			"Plan-time cannot see connections, so the refusal is reported at apply, with an explanation. Replacing the key, changing `base_url` and `enabled` stay allowed.\n\n" +
			"**Name adoption.** A create (or a rename) to a name that bank connections already record is allowed only when their mode and environment equal this application's; " +
			"the application then adopts those connections, and the provider shows a warning with their count. Otherwise Ledger refuses with `bank_application_name_in_use`; choose another name. " +
			"A disabled application is not used: its connections show as disconnected until it is enabled again.\n\n" +
			"Import with the name or the identifier: `terraform import ledger_bank_application.example <name or id>`. The key is not imported; after an import, " +
			"raising `private_key_wo_version` writes it again.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{Computed: true, MarkdownDescription: "The Ledger identifier (a ULID), the stable key of the application and of its sealed key.",
				PlanModifiers: computedFixed},
			"name": schema.StringAttribute{Required: true,
				Validators: []validator.String{stringvalidator.RegexMatches(bankApplicationNameRegexp, "must be 1 to 64 lower-case letters, digits, '-' or '_', starting with a letter or digit")},
				MarkdownDescription: "The application's name, 1 to 64 of `a-z`, `0-9`, `-` and `_`, starting with a letter or digit. Connections record it. It can be renamed in place while no connection records the application. " +
					"A name already recorded by connections made with another mode or environment is refused; a name of a configured application is refused."},
			"provider_name": schema.StringAttribute{Computed: true, MarkdownDescription: "The banking-data provider (`enablebanking` is the only one).",
				PlanModifiers: computedFixed},
			"mode": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.OneOf("app", "developer")},
				MarkdownDescription: "Enable Banking's own mode: `app` (an unrestricted application) or `developer` (restricted to accounts linked to the application at the provider). " +
					"It is neither production nor sandbox: `environment` says that. Frozen while connections record the application."},
			"environment": schema.StringAttribute{Optional: true, Computed: true, Default: stringdefault.StaticString("production"),
				Validators:          []validator.String{stringvalidator.OneOf("production", "sandbox")},
				MarkdownDescription: "`production` (default) or `sandbox`. Frozen while connections record the application."},
			"app_id": schema.StringAttribute{Required: true, Validators: []validator.String{stringvalidator.LengthBetween(1, 64)},
				MarkdownDescription: "The application id (a UUID) from the Enable Banking Control Panel. It identifies your account at the provider, not a secret. Frozen while connections record the application."},
			"base_url": schema.StringAttribute{Optional: true,
				MarkdownDescription: "The provider's API address for this application. When absent the application uses the shared `base_url` of `ledger_settings_banking`. " +
					"Ledger validates it (an https address). Remove the attribute to go back to the shared one."},
			"enabled": schema.BoolAttribute{Optional: true, Computed: true, Default: booldefault.StaticBool(true),
				MarkdownDescription: "Whether the application is in force (default `true`). A disabled application is listed but refused for new connections, reconnects and institution lists; " +
					"its connections keep their data and show as disconnected."},
			"private_key_wo": schema.StringAttribute{Required: true, WriteOnly: true, Sensitive: true,
				MarkdownDescription: "The application's RSA private key, PEM encoded (PKCS#8 or PKCS#1, at least 2048 bits). Write-only: never stored in the plan or the state, and not shown. " +
					"Supply it from an ephemeral source, not a literal checked into version control. A change to this value alone does nothing; raise `private_key_wo_version` to send it. Replacing the key keeps the application, its id and its connections, but whether Enable Banking still accepts existing sessions after a key change (the new public key must also be registered at the provider) is **unverified**: check a refresh of the connections after rotating the key, and reconnect if it fails."},
			"private_key_wo_version": schema.Int64Attribute{Optional: true, Validators: []validator.Int64{int64validator.AtLeast(0)},
				MarkdownDescription: "A number you raise to replace the stored key with the current `private_key_wo`. Terraform stores it (it is not secret). " +
					"The key is always sent on create. Removing the version does not remove the key (Ledger cannot hold an application without one). Replacing the key keeps the application, its id and its connections, but whether Enable Banking still accepts existing sessions after a key change (the new public key must also be registered at the provider) is **unverified**: check a refresh of the connections after rotating the key, and reconnect if it fails."},
			"public_key_sha256": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{keyAttrsUnlessReplaced{}},
				MarkdownDescription: "The SHA-256 of the public key (DER SubjectPublicKeyInfo), lower-case hex, for comparing with the Control Panel without the key leaving Ledger."},
			"private_key_set": schema.BoolAttribute{Computed: true, PlanModifiers: []planmodifier.Bool{boolplanmodifier.UseStateForUnknown()},
				MarkdownDescription: "Whether Ledger holds the key."},
			"private_key_set_at": schema.StringAttribute{Computed: true, PlanModifiers: []planmodifier.String{keyAttrsUnlessReplaced{}},
				MarkdownDescription: "When the key was last written (RFC 3339, UTC)."},
			"private_key_state": schema.StringAttribute{Computed: true,
				MarkdownDescription: "`ok`, or `unreadable` when the stored key does not open with Ledger's key-encryption key (the application is then `failed`; write the key again)."},
			"source": schema.StringAttribute{Computed: true, MarkdownDescription: "Always `api`: this resource manages only stored applications.", PlanModifiers: computedFixed},
			"account_access": schema.StringAttribute{Computed: true,
				MarkdownDescription: "`all` reaches every account the person consents to; `linked_only` (developer mode) only accounts linked to the application at the provider."},
			"apply_state": schema.StringAttribute{Computed: true,
				MarkdownDescription: "Whether the application is in force: `applied`, or `failed` (it could not be built after the last write; see `apply_state_code`)."},
			"apply_state_code": schema.StringAttribute{Computed: true, MarkdownDescription: "A stable error code when `apply_state` is `failed` (for example `secret_unreadable`), else null. Never a value."},
			"apply_state_at":   schema.StringAttribute{Computed: true, MarkdownDescription: "When `apply_state` was last set (RFC 3339, UTC), or null."},
			"version":          schema.Int64Attribute{Computed: true, MarkdownDescription: "The optimistic-concurrency version. Changes are sent against the version Terraform last read; a stale one fails instead of overwriting."},
			"created_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When the application was created (RFC 3339, UTC).",
				PlanModifiers: computedFixed},
			"updated_at": schema.StringAttribute{Computed: true, MarkdownDescription: "When it last changed (RFC 3339, UTC)."},
		},
	}
}

func (r *bankApplicationResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	r.client = clientFromProviderData(req.ProviderData, &resp.Diagnostics)
}

// bankApplicationHint explains the refusals a bank application write can meet, in the terms of this resource.
func bankApplicationHint(err error) string {
	var ae *client.APIError
	if !errors.As(err, &ae) {
		return err.Error()
	}
	detail := err.Error()
	switch {
	case client.IsVersionConflict(err):
		return versionConflictDetail(err)
	case ae.Code == client.CodeSettingPinned:
		return detail + " Ledger's own configuration (a flag, the environment, a .env file or YAML) defines this application, so the API cannot change it. Remove the host-configured slot, or remove this resource from the state (terraform state rm); renaming the stored application is refused as well."
	case ae.Code == client.CodeBankApplicationNameInUse:
		return detail + " Bank connections already record this name with a different mode or environment, and adopting them is refused so that a sandbox or restricted application cannot silently stand in for a production one. Choose another name, or use the mode and environment those connections were made with (see data.ledger_bank_connections)."
	case ae.Code == client.CodeConflict:
		return detail + " Ledger answers conflict when the name is already taken or belongs to a configured application, and when a bank connection records the application: " +
			"then its name, mode, environment and app_id cannot change and it cannot be deleted. Disable it (enabled = false) instead."
	case ae.Code == client.CodeRootTokenRequired:
		return detail + " Writing a bank application needs the root token of the root account; configure the provider with that token for this change."
	case ae.Code == client.CodeReauthenticationRequired:
		return detail + " Sensitive writes need a recent sign-in when sent from a session; the provider uses an API token (the root token of the root account)."
	case ae.Status == http.StatusForbidden:
		return detail + " The token needs the integrations:read and integrations:write grants, and the root token of the root account for a write."
	case ae.Code == client.CodeSecretUnreadable:
		return detail + " The stored key does not open with Ledger's key-encryption key. Write it again by raising private_key_wo_version."
	}
	return detail
}

// privateKey reads the write-only key from the configuration. It is never put in a diagnostic.
func (r *bankApplicationResource) privateKey(ctx context.Context, cfg interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}, diags *diag.Diagnostics) (client.Secret, bool) {
	var key types.String
	diags.Append(cfg.GetAttribute(ctx, path.Root("private_key_wo"), &key)...)
	if diags.HasError() {
		return "", false
	}
	if key.IsNull() || key.IsUnknown() || key.ValueString() == "" {
		diags.AddAttributeError(path.Root("private_key_wo"), "A private key is required", "private_key_wo must be set to a non-empty PEM key when the key is sent.")
		return "", false
	}
	return client.Secret(key.ValueString()), true
}

// warnAdopted tells the person how many connections an application with this name took over. The count is read after the
// write, best effort: a failure to read is not a failure of the write.
func (r *bankApplicationResource) warnAdopted(ctx context.Context, name string, diags *diag.Diagnostics) {
	conns, err := r.client.ListBankConnections(ctx)
	if err != nil {
		return
	}
	n := 0
	for _, c := range conns {
		if c.Application == name {
			n++
		}
	}
	if n > 0 {
		diags.AddAttributeWarning(path.Root("name"), "The application adopted existing bank connections",
			fmt.Sprintf("%d bank connection(s) already recorded the name %q with the same mode and environment; they now use this application (Ledger audits it as bank_application.adopted).", n, name))
	}
}

func (r *bankApplicationResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan bankApplicationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	key, ok := r.privateKey(ctx, req.Config, &resp.Diagnostics)
	if !ok {
		return
	}
	in := client.BankApplicationCreate{Name: plan.Name.ValueString(), Mode: plan.Mode.ValueString(), Environment: plan.Environment.ValueString(),
		AppID: plan.AppID.ValueString(), BaseURL: nullableString(plan.BaseURL), PrivateKey: key}
	if !plan.Enabled.IsNull() && !plan.Enabled.IsUnknown() {
		e := plan.Enabled.ValueBool()
		in.Enabled = &e
	}
	a, err := r.client.CreateBankApplication(ctx, in)
	if err != nil {
		resp.Diagnostics.AddError("Creating the bank application failed", bankApplicationHint(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, bankApplicationFrom(a, plan.PrivateKeyWOVersion))...)
	r.warnAdopted(ctx, a.Name, &resp.Diagnostics)
}

// find reads the application of a state: by name, and when the name no longer exists by identifier, because the
// application may have been renamed outside Terraform. It reports false when the application is gone.
func (r *bankApplicationResource) find(ctx context.Context, name, id string) (client.BankApplication, bool, error) {
	a, err := r.client.GetBankApplication(ctx, name)
	if err == nil && a.Source == client.BankApplicationSourceAPI && (id == "" || a.ID == nil || *a.ID == id) {
		return a, true, nil
	}
	if err != nil && !client.IsNotFound(err) {
		return client.BankApplication{}, false, err
	}
	var cfgView *client.BankApplication
	if err == nil && a.Source == client.BankApplicationSourceConfig {
		// A host configuration now defines the name; the stored application (if any) is found by identifier below.
		if id == "" {
			return a, true, nil
		}
		cfgView = &a
	}
	if id == "" {
		return client.BankApplication{}, false, nil
	}
	stored, ok, err := r.findByID(ctx, id)
	if err != nil || !ok {
		return stored, ok, err
	}
	if cfgView != nil && stored.Name == cfgView.Name {
		// ADR-0018 point 5: a host-configured slot shadows this stored application. Report the configured view, so that
		// Read and Delete refuse instead of acting on a row the name no longer reaches.
		return *cfgView, true, nil
	}
	return stored, ok, nil
}

func (r *bankApplicationResource) findByID(ctx context.Context, id string) (client.BankApplication, bool, error) {
	all, err := r.client.ListBankApplications(ctx)
	if err != nil {
		return client.BankApplication{}, false, err
	}
	for _, a := range all {
		if a.ID != nil && *a.ID == id {
			return a, true, nil
		}
	}
	return client.BankApplication{}, false, nil
}

func (r *bankApplicationResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var st bankApplicationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	a, found, err := r.find(ctx, st.Name.ValueString(), st.ID.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Reading the bank application failed", bankApplicationHint(err))
		return
	}
	if !found {
		resp.State.RemoveResource(ctx)
		return
	}
	if a.Source != client.BankApplicationSourceAPI {
		resp.Diagnostics.AddError("The bank application is configured on the Ledger host",
			fmt.Sprintf("Ledger's own configuration now defines an application named %q (source %q), which the API cannot change. A host-configured slot shadows the stored application of this resource. Remove the host-configured slot, or remove this resource from the state (terraform state rm); renaming the stored application is refused as well.", a.Name, a.Source))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, bankApplicationFrom(a, st.PrivateKeyWOVersion))...)
}

func (r *bankApplicationResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan, st bankApplicationResourceModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var p client.BankApplicationPatch
	changed := false
	setStr := func(planned, prior types.String, dst **string) {
		if !planned.Equal(prior) {
			v := planned.ValueString()
			*dst = &v
			changed = true
		}
	}
	setStr(plan.Name, st.Name, &p.Name)
	setStr(plan.Mode, st.Mode, &p.Mode)
	setStr(plan.Environment, st.Environment, &p.Environment)
	setStr(plan.AppID, st.AppID, &p.AppID)
	if !plan.BaseURL.Equal(st.BaseURL) {
		p.BaseURL = new(*string)
		*p.BaseURL = nullableString(plan.BaseURL)
		changed = true
	}
	if !plan.Enabled.Equal(st.Enabled) {
		v := plan.Enabled.ValueBool()
		p.Enabled = &v
		changed = true
	}
	if !plan.PrivateKeyWOVersion.Equal(st.PrivateKeyWOVersion) {
		if plan.PrivateKeyWOVersion.IsNull() {
			resp.Diagnostics.AddAttributeWarning(path.Root("private_key_wo_version"), "The key stays in place",
				"private_key_wo_version was removed. Ledger cannot hold an application without a key, so nothing is removed or sent; raise the version to write a new key.")
		} else {
			key, ok := r.privateKey(ctx, req.Config, &resp.Diagnostics)
			if !ok {
				return
			}
			p.PrivateKey = &key
			changed = true
		}
	}
	var a client.BankApplication
	var err error
	// The application is addressed by its name as stored (a rename changes the address afterwards).
	if changed {
		a, err = r.client.UpdateBankApplication(ctx, st.Name.ValueString(), st.Version.ValueInt64(), p)
	} else {
		a, err = r.client.GetBankApplication(ctx, st.Name.ValueString())
	}
	if err != nil {
		resp.Diagnostics.AddError("Updating the bank application failed", bankApplicationHint(err))
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, bankApplicationFrom(a, plan.PrivateKeyWOVersion))...)
	if p.Name != nil {
		r.warnAdopted(ctx, a.Name, &resp.Diagnostics)
	}
}

// Delete removes the application and its stored key. Ledger refuses while a connection records it.
func (r *bankApplicationResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var st bankApplicationResourceModel
	resp.Diagnostics.Append(req.State.Get(ctx, &st)...)
	if resp.Diagnostics.HasError() {
		return
	}
	cur, found, err := r.find(ctx, st.Name.ValueString(), st.ID.ValueString())
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Reading the bank application before deleting it failed", bankApplicationHint(err))
		return
	case !found:
		return
	case cur.Source != client.BankApplicationSourceAPI || cur.Version == nil:
		resp.Diagnostics.AddError("The bank application is configured on the Ledger host", "A host-configured slot shadows this stored application, and Ledger cannot delete an application its own configuration defines. Remove the host-configured slot, or remove this resource from the state (terraform state rm); renaming is refused as well.")
		return
	}
	// The version just read is used: the intent is "gone", whatever else changed meanwhile.
	if err := r.client.DeleteBankApplication(ctx, cur.Name, *cur.Version); err != nil {
		resp.Diagnostics.AddError("Deleting the bank application failed", bankApplicationHint(err))
	}
}

func (r *bankApplicationResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var a client.BankApplication
	if client.ValidID(req.ID) {
		got, found, err := r.findByID(ctx, req.ID)
		if err != nil {
			resp.Diagnostics.AddError("Reading the bank application failed", bankApplicationHint(err))
			return
		}
		if !found {
			resp.Diagnostics.AddError("No such bank application", fmt.Sprintf("Ledger has no stored bank application with the identifier %s.", req.ID))
			return
		}
		a = got
	} else {
		got, err := r.client.GetBankApplication(ctx, req.ID)
		if err != nil {
			if client.IsNotFound(err) {
				resp.Diagnostics.AddError("No such bank application", fmt.Sprintf("Ledger has no bank application named %q (import by name or identifier).", req.ID))
				return
			}
			resp.Diagnostics.AddError("Reading the bank application failed", bankApplicationHint(err))
			return
		}
		a = got
	}
	if a.Source != client.BankApplicationSourceAPI || a.ID == nil {
		resp.Diagnostics.AddError("The bank application is configured on the Ledger host",
			fmt.Sprintf("%q is defined by Ledger's own configuration (source %q): it is read-only and cannot be managed or imported. Use data.ledger_bank_applications to read it.", a.Name, a.Source))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), *a.ID)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), a.Name)...)
}
