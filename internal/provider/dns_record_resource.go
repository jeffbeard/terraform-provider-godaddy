package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/int64default"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// defaultTTL is the TTL of a group whose configuration does not set one.
const defaultTTL = 3600

var (
	_ resource.Resource                   = (*dnsRecordResource)(nil)
	_ resource.ResourceWithConfigure      = (*dnsRecordResource)(nil)
	_ resource.ResourceWithValidateConfig = (*dnsRecordResource)(nil)
	_ resource.ResourceWithModifyPlan     = (*dnsRecordResource)(nil)
	_ resource.ResourceWithImportState    = (*dnsRecordResource)(nil)
)

// dnsRecordResource is godaddy_dns_record. It is the Terraform side only:
// it converts between Terraform's values and a group, and reports results.
// What it does at GoDaddy is in dns_record_ops.go.
type dnsRecordResource struct {
	data *providerData
}

// NewDNSRecordResource returns the godaddy_dns_record resource.
func NewDNSRecordResource() resource.Resource {
	return &dnsRecordResource{}
}

type dnsRecordModel struct {
	ID       types.String `tfsdk:"id"`
	Domain   types.String `tfsdk:"domain"`
	Type     types.String `tfsdk:"type"`
	Name     types.String `tfsdk:"name"`
	TTL      types.Int64  `tfsdk:"ttl"`
	Customer types.String `tfsdk:"customer"`
	Records  types.Set    `tfsdk:"record"`
}

type recordModel struct {
	Data     types.String `tfsdk:"data"`
	Priority types.Int64  `tfsdk:"priority"`
	Weight   types.Int64  `tfsdk:"weight"`
	Port     types.Int64  `tfsdk:"port"`
	Service  types.String `tfsdk:"service"`
	Protocol types.String `tfsdk:"protocol"`
	Flags    types.Int64  `tfsdk:"flags"`
	Tag      types.String `tfsdk:"tag"`
}

var recordObjectType = types.ObjectType{AttrTypes: map[string]attr.Type{
	"data":     types.StringType,
	"priority": types.Int64Type,
	"weight":   types.Int64Type,
	"port":     types.Int64Type,
	"service":  types.StringType,
	"protocol": types.StringType,
	"flags":    types.Int64Type,
	"tag":      types.StringType,
}}

func (r *dnsRecordResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_dns_record"
}

func (r *dnsRecordResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Manages every DNS record of one type at one name in a GoDaddy domain, for example all MX records at `@`. " +
			"It reads and writes only that type and name. Records of other types, or at other names, are never changed. " +
			"If records of this type already exist at this name, create fails and tells you how to import them.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "`domain/type/name`.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"type": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The record type, in upper case: `A`, `AAAA`, `CAA`, `CNAME`, `MX`, `SRV` or `TXT`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"name": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The record name relative to the domain, in lower case with no trailing dot. `@` is the domain itself. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"ttl": schema.Int64Attribute{
				Optional:            true,
				Computed:            true,
				Default:             int64default.StaticInt64(defaultTTL),
				MarkdownDescription: "Time to live in seconds, shared by every record in the group. At least 600. Defaults to 3600.",
			},
			"customer": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
		},
		Blocks: map[string]schema.Block{
			"record": schema.SetNestedBlock{
				MarkdownDescription: "One record. At least one is required.",
				NestedObject: schema.NestedBlockObject{
					Attributes: map[string]schema.Attribute{
						"data": schema.StringAttribute{
							Required:            true,
							MarkdownDescription: "The value: an address for `A` and `AAAA`, a hostname for `CNAME`, `MX` and `SRV`, the text for `TXT`, the value alone for `CAA`.",
						},
						"priority": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `MX` and `SRV`. Not allowed on other types.",
						},
						"weight": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`. Not allowed on other types.",
						},
						"port": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`. Not allowed on other types.",
						},
						"service": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`, such as `_sip`. Not allowed on other types.",
						},
						"protocol": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `SRV`, such as `_tcp`. Not allowed on other types.",
						},
						"flags": schema.Int64Attribute{
							Optional:            true,
							MarkdownDescription: "Required for `CAA`, 0 to 255. Not allowed on other types.",
						},
						"tag": schema.StringAttribute{
							Optional:            true,
							MarkdownDescription: "Required for `CAA`, such as `issue` or `issuewild`. Not allowed on other types.",
						},
					},
				},
			},
		},
	}
}

func (r *dnsRecordResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("godaddy_dns_record was given %T. This is a bug in the provider.", req.ProviderData))
		return
	}
	r.data = data
}

// ready reports whether the resource may send requests. It is the first
// thing every operation checks, before any request.
func (r *dnsRecordResource) ready(diags *diag.Diagnostics) bool {
	if r.data == nil || r.data.client == nil {
		diags.AddError("The GoDaddy provider is not configured",
			"godaddy_dns_record has no API client. Check the provider's token and baseurl.")
		return false
	}
	if detail := baseURLProblem(r.data.baseURL); detail != "" {
		diags.AddError("Refusing to use this baseurl", detail)
		return false
	}
	return true
}

// toGroup converts Terraform's values to a group. A value that is not known
// yet is left at its zero value and named in the second result. That happens
// while a configuration that refers to another resource is being validated
// or planned; at apply everything is known.
func toGroup(ctx context.Context, m dnsRecordModel) (group, unknowns, diag.Diagnostics) {
	u := unknowns{
		domain:  m.Domain.IsUnknown(),
		kind:    m.Type.IsUnknown(),
		name:    m.Name.IsUnknown(),
		ttl:     m.TTL.IsUnknown(),
		records: m.Records.IsUnknown(),
	}
	g := group{
		Customer: m.Customer.ValueString(),
		Domain:   m.Domain.ValueString(),
		Type:     m.Type.ValueString(),
		Name:     m.Name.ValueString(),
		TTL:      defaultTTL,
	}
	if !m.TTL.IsNull() && !m.TTL.IsUnknown() {
		g.TTL = m.TTL.ValueInt64()
	}

	var models []recordModel
	if !m.Records.IsNull() && !m.Records.IsUnknown() {
		if diags := m.Records.ElementsAs(ctx, &models, false); diags.HasError() {
			return group{}, u, diags
		}
	}
	number := func(v types.Int64) *int64 {
		if v.IsUnknown() {
			return nil
		}
		return v.ValueInt64Pointer()
	}
	text := func(v types.String) *string {
		if v.IsUnknown() {
			return nil
		}
		return v.ValueStringPointer()
	}
	for _, rm := range models {
		g.Records = append(g.Records, record{
			Data:     rm.Data.ValueString(),
			Priority: number(rm.Priority),
			Weight:   number(rm.Weight),
			Port:     number(rm.Port),
			Service:  text(rm.Service),
			Protocol: text(rm.Protocol),
			Flags:    number(rm.Flags),
			Tag:      text(rm.Tag),
		})
		unknown := map[string]bool{}
		for name, isUnknown := range map[string]bool{
			"data": rm.Data.IsUnknown(), "priority": rm.Priority.IsUnknown(), "weight": rm.Weight.IsUnknown(),
			"port": rm.Port.IsUnknown(), "service": rm.Service.IsUnknown(), "protocol": rm.Protocol.IsUnknown(),
			"flags": rm.Flags.IsUnknown(), "tag": rm.Tag.IsUnknown(),
		} {
			if isUnknown {
				unknown[name] = true
			}
		}
		u.fields = append(u.fields, unknown)
	}
	return g, u, nil
}

// problemsIn checks a configuration or a plan: every known value of the
// group, and customer when it is set.
func problemsIn(ctx context.Context, m dnsRecordModel) (group, unknowns, []problem, diag.Diagnostics) {
	g, u, diags := toGroup(ctx, m)
	if diags.HasError() {
		return g, u, nil, diags
	}
	problems := validateKnown(g, u)
	if !m.Customer.IsNull() && !m.Customer.IsUnknown() {
		if detail := customerProblem(m.Customer.ValueString()); detail != "" {
			problems = append(problems, problem{"customer", "Invalid customer", detail})
		}
	}
	return g, u, problems, nil
}

// customerAdded reports whether plan sets customer on the group that state
// holds without one. Terraform replaces the resource for that, which deletes
// the records and creates them again.
func customerAdded(state, plan dnsRecordModel) bool {
	sameGroup := state.Domain.Equal(plan.Domain) && state.Type.Equal(plan.Type) && state.Name.Equal(plan.Name)
	return sameGroup && state.Customer.IsNull() && !plan.Customer.IsNull() && !plan.Customer.IsUnknown()
}

// recordSet converts records to the value of the record block.
func recordSet(ctx context.Context, records []record) (types.Set, diag.Diagnostics) {
	models := make([]recordModel, len(records))
	for i, r := range records {
		models[i] = recordModel{
			Data:     types.StringValue(r.Data),
			Priority: types.Int64PointerValue(r.Priority),
			Weight:   types.Int64PointerValue(r.Weight),
			Port:     types.Int64PointerValue(r.Port),
			Service:  types.StringPointerValue(r.Service),
			Protocol: types.StringPointerValue(r.Protocol),
			Flags:    types.Int64PointerValue(r.Flags),
			Tag:      types.StringPointerValue(r.Tag),
		}
	}
	return types.SetValueFrom(ctx, recordObjectType, models)
}

func addProblems(diags *diag.Diagnostics, problems []problem) {
	for _, p := range problems {
		diags.AddAttributeError(path.Root(p.Attr), p.Summary, p.Detail)
	}
}

func addNotices(diags *diag.Diagnostics, notices []notice) {
	for _, n := range notices {
		diags.AddWarning(n.Summary, n.Detail)
	}
}

// warnIfServedElsewhere warns when the domain's nameservers are not
// GoDaddy's. GoDaddy then still stores and returns the zone's records, but
// no resolver sees them. It is a warning, not an error: refusing would also
// block destroy, import, and preparing records before a domain moves in.
func (r *dnsRecordResource) warnIfServedElsewhere(ctx context.Context, g group, diags *diag.Diagnostics) {
	if r.data.nameservers.servedElsewhere(ctx, r.data.client, g.Customer, g.Domain) {
		diags.AddWarning("These records are not being served",
			fmt.Sprintf("The nameservers of %s are not GoDaddy's, so these records are not being served. GoDaddy still stores them, and this resource still manages them there.", g.Domain))
	}
}

// ValidateConfig runs at validate and plan time. Nothing in it needs GoDaddy.
func (r *dnsRecordResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config dnsRecordModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// A value that is not known yet is skipped here and checked in Create
	// and Update, when everything is known.
	_, _, problems, diags := problemsIn(ctx, config)
	resp.Diagnostics.Append(diags...)
	addProblems(&resp.Diagnostics, problems)
}

// ModifyPlan warns about the one replace that is easy to cause by accident.
func (r *dnsRecordResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) {
	if req.State.Raw.IsNull() || req.Plan.Raw.IsNull() {
		return
	}
	var state, plan dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if customerAdded(state, plan) {
		resp.Diagnostics.AddAttributeWarning(path.Root("customer"), "Setting customer replaces this record group",
			fmt.Sprintf("This resource was created or imported without customer. Setting it now makes Terraform delete the %s records at %q and create them again. To avoid that, remove the resource from state and import it with the ID %s/%s.",
				plan.Type.ValueString(), plan.Name.ValueString(), plan.Customer.ValueString(), state.ID.ValueString()))
	}
}

func (r *dnsRecordResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g, u, problems, diags := problemsIn(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if u.any() {
		resp.Diagnostics.AddError("Unknown value at apply", "A value of this godaddy_dns_record is still unknown. This is a bug in the provider.")
	}
	addProblems(&resp.Diagnostics, problems)
	if resp.Diagnostics.HasError() {
		return
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := createGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not create the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)

	plan.ID = types.StringValue(g.id())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *dnsRecordResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	identity := group{
		Customer: state.Customer.ValueString(),
		Domain:   state.Domain.ValueString(),
		Type:     state.Type.ValueString(),
		Name:     state.Name.ValueString(),
	}

	r.warnIfServedElsewhere(ctx, identity, &resp.Diagnostics)
	got, gone, notices, err := readGroup(ctx, r.data.client, identity)
	if err != nil {
		resp.Diagnostics.AddError("Could not read the DNS record group", err.Error())
		return
	}
	if gone {
		resp.State.RemoveResource(ctx)
		return
	}
	addNotices(&resp.Diagnostics, notices)

	records, diags := recordSet(ctx, got.Records)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	state.ID = types.StringValue(identity.id())
	state.TTL = types.Int64Value(got.TTL)
	state.Records = records
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *dnsRecordResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan dnsRecordModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g, u, problems, diags := problemsIn(ctx, plan)
	resp.Diagnostics.Append(diags...)
	if u.any() {
		resp.Diagnostics.AddError("Unknown value at apply", "A value of this godaddy_dns_record is still unknown. This is a bug in the provider.")
	}
	addProblems(&resp.Diagnostics, problems)
	if resp.Diagnostics.HasError() {
		return
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := updateGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not update the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)

	plan.ID = types.StringValue(g.id())
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

func (r *dnsRecordResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state dnsRecordModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.ready(&resp.Diagnostics) {
		return
	}
	g := group{
		Customer: state.Customer.ValueString(),
		Domain:   state.Domain.ValueString(),
		Type:     state.Type.ValueString(),
		Name:     state.Name.ValueString(),
	}

	r.warnIfServedElsewhere(ctx, g, &resp.Diagnostics)
	notices, err := deleteGroup(ctx, r.data.client, g)
	if err != nil {
		resp.Diagnostics.AddError("Could not delete the DNS record group", err.Error())
		return
	}
	addNotices(&resp.Diagnostics, notices)
}

// ImportState accepts domain/type/name, or customer/domain/type/name for a
// reseller. It only fills in which group to manage; Read then fetches it.
func (r *dnsRecordResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	if !r.ready(&resp.Diagnostics) {
		return
	}
	parts := strings.Split(req.ID, "/")
	var customer types.String
	switch len(parts) {
	case 3:
		customer = types.StringNull()
	case 4:
		customer = types.StringValue(parts[0])
		parts = parts[1:]
	default:
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("The import ID is %q. It must be domain/type/name, such as example.org/MX/@, or customer/domain/type/name for a reseller.", req.ID))
		return
	}
	if !customer.IsNull() {
		if detail := customerProblem(customer.ValueString()); detail != "" {
			resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("The import ID is %q. %s", req.ID, detail))
			return
		}
	}
	domain, recordType, name := parts[0], parts[1], parts[2]
	if problems := validateIdentity(domain, recordType, name); len(problems) > 0 {
		for _, p := range problems {
			resp.Diagnostics.AddError("Invalid import ID: "+p.Summary, p.Detail)
		}
		return
	}

	identity := group{Domain: domain, Type: recordType, Name: name}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), identity.id())...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("domain"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("type"), recordType)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("name"), name)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("customer"), customer)...)
}
