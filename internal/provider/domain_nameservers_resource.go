package provider

import (
	"context"
	"fmt"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

const nameserversType = "godaddy_domain_nameservers"

var (
	_ resource.Resource                   = (*domainNameserversResource)(nil)
	_ resource.ResourceWithConfigure      = (*domainNameserversResource)(nil)
	_ resource.ResourceWithValidateConfig = (*domainNameserversResource)(nil)
	_ resource.ResourceWithImportState    = (*domainNameserversResource)(nil)
)

// domainNameserversResource is godaddy_domain_nameservers. It is the
// Terraform side only; what it does at GoDaddy is in nameservers_ops.go.
type domainNameserversResource struct {
	data *providerData
}

// NewDomainNameserversResource returns the godaddy_domain_nameservers resource.
func NewDomainNameserversResource() resource.Resource {
	return &domainNameserversResource{}
}

type domainNameserversModel struct {
	ID          types.String `tfsdk:"id"`
	Domain      types.String `tfsdk:"domain"`
	Customer    types.String `tfsdk:"customer"`
	Nameservers types.Set    `tfsdk:"nameservers"`
	Previous    types.Set    `tfsdk:"previous_nameservers"`
}

func (r *domainNameserversResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_domain_nameservers"
}

func (r *domainNameserversResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	replace := []planmodifier.String{stringplanmodifier.RequiresReplace()}
	resp.Schema = schema.Schema{
		MarkdownDescription: "Sets the nameservers a GoDaddy domain is delegated to. It does not copy DNS records: the new nameservers must already serve the zone. " +
			"Destroying this resource sends nothing to GoDaddy and leaves the nameservers as they are.",
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:            true,
				MarkdownDescription: "The domain name.",
				PlanModifiers:       []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
			},
			"domain": schema.StringAttribute{
				Required:            true,
				MarkdownDescription: "The registered domain name, in lower case, such as `example.org`. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"nameservers": schema.SetAttribute{
				Required:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "The hostnames of the nameservers, at least two, in lower case with no trailing dot.",
			},
			"customer": schema.StringAttribute{
				Optional:            true,
				MarkdownDescription: "Shopper ID, for resellers managing a domain bought outside their own account. Changing it replaces the resource.",
				PlanModifiers:       replace,
			},
			"previous_nameservers": schema.SetAttribute{
				Computed:            true,
				ElementType:         types.StringType,
				MarkdownDescription: "The nameservers the domain had when this resource was created, for putting them back by hand. It never changes afterwards, and is empty after an import.",
				PlanModifiers:       []planmodifier.Set{setplanmodifier.UseStateForUnknown()},
			},
		},
	}
}

func (r *domainNameserversResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	data, ok := req.ProviderData.(*providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data",
			fmt.Sprintf("%s was given %T. This is a bug in the provider.", nameserversType, req.ProviderData))
		return
	}
	r.data = data
}

// nameserversProblems checks every known value of a configuration or a
// plan. A value that is not known yet is skipped: nameservers often come
// from another resource, such as a hosted zone that does not exist yet.
func nameserversProblems(ctx context.Context, m domainNameserversModel) ([]problem, diag.Diagnostics) {
	var problems []problem
	if !m.Domain.IsUnknown() {
		if detail := domainProblem(m.Domain.ValueString()); detail != "" {
			problems = append(problems, problem{"domain", "Invalid domain", detail})
		}
	}
	if !m.Customer.IsNull() && !m.Customer.IsUnknown() {
		if detail := customerProblem(m.Customer.ValueString()); detail != "" {
			problems = append(problems, problem{"customer", "Invalid customer", detail})
		}
	}
	if m.Nameservers.IsUnknown() {
		return problems, nil
	}
	var hosts []types.String
	if diags := m.Nameservers.ElementsAs(ctx, &hosts, false); diags.HasError() {
		return nil, diags
	}
	if len(hosts) < 2 {
		problems = append(problems, problem{"nameservers", "Too few nameservers",
			fmt.Sprintf("nameservers has %d. GoDaddy requires at least two.", len(hosts))})
	}
	for _, h := range hosts {
		if h.IsUnknown() {
			continue
		}
		host := h.ValueString()
		detail := hostProblem(host)
		if detail == "" && !strings.Contains(host, ".") {
			detail = "it must be a full hostname such as ns1.example.net"
		}
		if detail != "" {
			problems = append(problems, problem{"nameservers", "Invalid nameserver", fmt.Sprintf("nameserver %q is not valid: %s", host, detail)})
		}
	}
	return problems, nil
}

// ValidateConfig runs at validate and plan time. Nothing in it needs GoDaddy.
func (r *domainNameserversResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var config domainNameserversModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &config)...)
	if resp.Diagnostics.HasError() {
		return
	}
	problems, diags := nameserversProblems(ctx, config)
	resp.Diagnostics.Append(diags...)
	addProblems(&resp.Diagnostics, problems)
}

// change is create and update: both set the nameservers and wait. It returns
// the nameservers found before the change.
func (r *domainNameserversResource) change(ctx context.Context, plan domainNameserversModel, adopt bool, diags *diag.Diagnostics) (previous []string, ok bool) {
	if !r.data.ready(nameserversType, diags) {
		return nil, false
	}
	// Values that were unknown when the configuration was validated are
	// known now, so check again before anything is sent.
	problems, problemDiags := nameserversProblems(ctx, plan)
	diags.Append(problemDiags...)
	addProblems(diags, problems)
	var want []string
	diags.Append(plan.Nameservers.ElementsAs(ctx, &want, false)...)
	if diags.HasError() {
		return nil, false
	}

	previous, notices, err := changeNameservers(ctx, r.data.client, plan.Customer.ValueString(), plan.Domain.ValueString(), want, adopt)
	if err != nil {
		diags.AddError("Could not change the nameservers", err.Error())
		return nil, false
	}
	addNotices(diags, notices)
	addNotices(diags, notServedByGoDaddy(plan.Domain.ValueString(), want))
	return previous, true
}

func (r *domainNameserversResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var plan domainNameserversModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	previous, ok := r.change(ctx, plan, true, &resp.Diagnostics)
	if !ok {
		return
	}
	set, diags := types.SetValueFrom(ctx, types.StringType, previous)
	resp.Diagnostics.Append(diags...)
	plan.ID = plan.Domain
	plan.Previous = set
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Read never removes the resource from state: a domain always has
// nameservers, so every failure to read them is an error.
func (r *domainNameserversResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var state domainNameserversModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() || !r.data.ready(nameserversType, &resp.Diagnostics) {
		return
	}
	found, err := readNameservers(ctx, r.data.client, state.Customer.ValueString(), state.Domain.ValueString())
	if err != nil {
		resp.Diagnostics.AddError("Could not read the nameservers", err.Error())
		return
	}
	set, diags := types.SetValueFrom(ctx, types.StringType, found)
	resp.Diagnostics.Append(diags...)
	state.ID = state.Domain
	state.Nameservers = set
	resp.Diagnostics.Append(resp.State.Set(ctx, state)...)
}

func (r *domainNameserversResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var plan domainNameserversModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	// previous_nameservers is already in the plan, copied from state.
	if _, ok := r.change(ctx, plan, false, &resp.Diagnostics); !ok {
		return
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, plan)...)
}

// Delete sends nothing, so it does not need a client or a safe baseurl.
func (r *domainNameserversResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var state domainNameserversModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	var remaining, previous []string
	resp.Diagnostics.Append(state.Nameservers.ElementsAs(ctx, &remaining, false)...)
	resp.Diagnostics.Append(state.Previous.ElementsAs(ctx, &previous, false)...)
	addNotices(&resp.Diagnostics, []notice{leftInPlace(state.Domain.ValueString(), remaining, previous)})
}

// ImportState accepts domain, or customer/domain for a reseller. It only
// fills in which domain to manage; Read then fetches the nameservers.
func (r *domainNameserversResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	customer, domain := types.StringNull(), req.ID
	if before, after, found := strings.Cut(req.ID, "/"); found {
		customer, domain = types.StringValue(before), after
		if detail := customerProblem(before); detail != "" {
			resp.Diagnostics.AddError("Invalid import ID", fmt.Sprintf("The import ID is %q. %s", req.ID, detail))
			return
		}
	}
	if detail := domainProblem(domain); detail != "" {
		resp.Diagnostics.AddError("Invalid import ID",
			fmt.Sprintf("The import ID is %q. It must be the domain, such as example.org, or customer/domain for a reseller. %s", req.ID, detail))
		return
	}
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("domain"), domain)...)
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("customer"), customer)...)
	// Import cannot know what the nameservers were before this resource.
	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("previous_nameservers"), types.SetValueMust(types.StringType, nil))...)
}
