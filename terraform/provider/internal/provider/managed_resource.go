package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// documentSpec says what one managed kind is: a dashboard or a saved query.
type documentSpec struct {
	typeSuffix  string // the resource type without the provider prefix
	collection  string // the route segment under /api/insights
	label       string // the noun for messages
	description string
}

// managedResource is the lifecycle of one managed document kind. Each write carries the ownership headers.
type managedResource struct {
	spec   documentSpec
	client *client
}

// documentModel is the state and the plan of a managed document.
type documentModel struct {
	ID           types.String `tfsdk:"id"`
	Document     types.String `tfsdk:"document"`
	DocumentJSON types.String `tfsdk:"document_json"`
	ETag         types.String `tfsdk:"etag"`
	ManagedAt    types.String `tfsdk:"managed_at"`
	Adopt        types.Bool   `tfsdk:"adopt"`
}

func (r *managedResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.typeSuffix
}

func (r *managedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Description: r.spec.description,
		Attributes: map[string]schema.Attribute{
			"id": schema.StringAttribute{
				Computed:    true,
				Description: "The id the document names.",
			},
			"document": schema.StringAttribute{
				Optional:    true,
				Computed:    true,
				Description: "The document as JSON or YAML. Rows are compiled into layouts.",
			},
			"document_json": schema.StringAttribute{
				Computed:    true,
				Description: "The saved document as canonical JSON: keys sorted, numbers in their plain form.",
			},
			"etag": schema.StringAttribute{
				Computed:    true,
				Description: "The version of the saved document the next write must name.",
			},
			"managed_at": schema.StringAttribute{
				Computed:    true,
				Description: "When the server last applied the managed document, or null when it is not managed.",
			},
			"adopt": schema.BoolAttribute{
				Optional:    true,
				Computed:    true,
				Default:     booldefault.StaticBool(false),
				Description: "Take over a document that exists and is not managed, or is managed from another source.",
			},
		},
	}
}

func (r *managedResource) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}
	c, ok := req.ProviderData.(*client)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider data", fmt.Sprintf("expected the provider client, got %T", req.ProviderData))
		return
	}
	r.client = c
}

func (r *managedResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var doc types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("document"), &doc)...)
	if resp.Diagnostics.HasError() || doc.IsUnknown() {
		return
	}
	if doc.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Missing document", "Set document to the JSON or YAML text of the "+r.spec.label+".")
		return
	}
	if _, _, err := canonicalText(doc.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
	}
}

// ModifyPlan compares the configured document with the saved one as JSON values. When they are equal, the plan keeps
// the prior document text, its ETag and its managed time, so a formatting-only change plans nothing. A changed id
// forces replacement.
func (r *managedResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) { //nolint:gocritic // the framework interface fixes this signature
	if req.Plan.Raw.IsNull() {
		return
	}
	var plan documentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() || plan.Document.IsUnknown() || plan.Document.IsNull() {
		return
	}
	canonical, id, err := canonicalText(plan.Document.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
		return
	}
	plan.ID = types.StringValue(id)
	plan.DocumentJSON = types.StringValue(canonical)
	if !req.State.Raw.IsNull() {
		var state documentModel
		resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
		if resp.Diagnostics.HasError() {
			return
		}
		planAgainstState(&plan, &state, id, canonical, resp)
	}
	resp.Diagnostics.Append(resp.Plan.Set(ctx, &plan)...)
}

// planAgainstState applies the rules that compare a plan with the prior state.
func planAgainstState(plan, state *documentModel, id, canonical string, resp *resource.ModifyPlanResponse) {
	if !state.ID.IsNull() && state.ID.ValueString() != id {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("id"))
	}
	if sameAsSaved(state, canonical) && plan.Adopt.Equal(state.Adopt) {
		plan.Document = state.Document
		plan.ETag = state.ETag
		plan.ManagedAt = state.ManagedAt
	}
}

// sameAsSaved says whether the prior state holds the canonical document, with the text it was configured from.
func sameAsSaved(state *documentModel, canonical string) bool {
	return !state.DocumentJSON.IsNull() && state.DocumentJSON.ValueString() == canonical && !state.Document.IsNull()
}

func (r *managedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

func (r *managedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) { //nolint:gocritic // the framework interface fixes this signature
	var plan documentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, id, err := documentBody(plan.Document)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
		return
	}
	adopt := plan.Adopt.ValueBool()
	out, err := r.client.put(ctx, r.spec.collection, id, body, writeOptions{ifNoneMatch: "*", adopt: adopt})
	if err != nil {
		resp.Diagnostics.AddError("Create failed", err.Error())
		return
	}
	if out.status == 412 && adopt {
		// The document exists. Adopting it takes its current version as the one this write replaces.
		out, err = r.adoptExisting(ctx, id, body)
		if err != nil {
			resp.Diagnostics.AddError("Adopt failed", err.Error())
			return
		}
	}
	if err := r.refusal(out, id, "create"); err != nil {
		resp.Diagnostics.AddError("Create failed", err.Error())
		return
	}
	applyWrite(&plan, out, body, id)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

// adoptExisting reads the stored document and writes over it, naming its ETag. It is the create path of adopt = true.
func (r *managedResource) adoptExisting(ctx context.Context, id string, body []byte) (*apiResponse, error) {
	current, err := r.client.get(ctx, r.spec.collection, id)
	if err != nil {
		return nil, err
	}
	if current.status != 200 {
		return current, nil
	}
	return r.client.put(ctx, r.spec.collection, id, body, writeOptions{ifMatch: current.header.Get("ETag"), adopt: true})
}

func (r *managedResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) { //nolint:gocritic // the framework interface fixes this signature
	var state documentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	out, err := r.client.get(ctx, r.spec.collection, id)
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	if out.status == 404 {
		resp.State.RemoveResource(ctx)
		return
	}
	if out.status != 200 {
		resp.Diagnostics.AddError("Read failed", fmt.Sprintf("%s %q: %s", r.spec.label, id, serverError(out)))
		return
	}
	canonical, err := canonicalBytes(out.body)
	if err != nil {
		resp.Diagnostics.AddError("Read failed", err.Error())
		return
	}
	refreshFromServer(&state, out, canonical)
	if !savedTextMatches(state.Document, string(canonical)) {
		// A document changed outside Terraform, or imported: the configuration takes the saved text, so the next
		// plan shows the difference.
		text, err := indentedDocument(out.body)
		if err != nil {
			resp.Diagnostics.AddError("Read failed", err.Error())
			return
		}
		state.Document = types.StringValue(text)
	}
	resp.Diagnostics.Append(resp.State.Set(ctx, &state)...)
}

// refreshFromServer copies what the server holds into the state.
func refreshFromServer(state *documentModel, out *apiResponse, canonical []byte) {
	state.DocumentJSON = types.StringValue(string(canonical))
	state.ETag = types.StringValue(out.header.Get("ETag"))
	state.ManagedAt = managedAtValue(out.header)
	state.Adopt = adoptOrFalse(state.Adopt)
}

// savedTextMatches says whether the configured text holds the canonical document.
func savedTextMatches(doc types.String, canonical string) bool {
	if doc.IsNull() || doc.IsUnknown() {
		return false
	}
	same, _, err := canonicalText(doc.ValueString())
	return err == nil && same == canonical
}

func (r *managedResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) { //nolint:gocritic // the framework interface fixes this signature
	var plan, state documentModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &plan)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, id, err := documentBody(plan.Document)
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
		return
	}
	out, err := r.client.put(ctx, r.spec.collection, id, body, writeOptions{ifMatch: state.ETag.ValueString(), adopt: plan.Adopt.ValueBool()})
	if err != nil {
		resp.Diagnostics.AddError("Update failed", err.Error())
		return
	}
	if err := r.refusal(out, id, "update"); err != nil {
		resp.Diagnostics.AddError("Update failed", err.Error())
		return
	}
	applyWrite(&plan, out, body, id)
	resp.Diagnostics.Append(resp.State.Set(ctx, &plan)...)
}

func (r *managedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) { //nolint:gocritic // the framework interface fixes this signature
	var state documentModel
	resp.Diagnostics.Append(req.State.Get(ctx, &state)...)
	if resp.Diagnostics.HasError() {
		return
	}
	id := state.ID.ValueString()
	out, err := r.client.delete(ctx, r.spec.collection, id, state.ETag.ValueString(), state.Adopt.ValueBool())
	if err != nil {
		resp.Diagnostics.AddError("Delete failed", err.Error())
		return
	}
	if out.status == 404 {
		return
	}
	if err := r.refusal(out, id, "delete"); err != nil {
		resp.Diagnostics.AddError("Delete failed", err.Error())
	}
}

// documentBody turns the configured text into the canonical JSON a write sends, and the id it is written under.
func documentBody(doc types.String) (body []byte, id string, err error) {
	canonical, id, err := canonicalText(doc.ValueString())
	if err != nil {
		return nil, "", err
	}
	return []byte(canonical), id, nil
}

// refusal turns a write's response into an error, or nil for a success. A 409 carries the server's own text. A 412
// is the ETag rule: on create it means the document exists; on update and delete it means it changed since the read.
func (r *managedResource) refusal(out *apiResponse, id, action string) error {
	switch {
	case out.status >= 200 && out.status < 300:
		return nil
	case out.status == 409:
		return errors.New(serverError(out))
	case out.status == 412 && action == "create":
		return fmt.Errorf("%s %q already exists: set adopt = true to take it over, or import it with terraform import", r.spec.label, id)
	case out.status == 412:
		return fmt.Errorf("%s %q changed on the server since the last refresh; run terraform plan again to read it", r.spec.label, id)
	default:
		return fmt.Errorf("%s %q: %s", r.spec.label, id, serverError(out))
	}
}

// applyWrite sets the computed attributes from the server's answer to a write.
func applyWrite(m *documentModel, out *apiResponse, sent []byte, id string) {
	saved := sent
	if len(out.body) > 0 {
		saved = out.body
	}
	canonical, err := canonicalBytes(saved)
	if err != nil {
		canonical = sent
	}
	m.ID = types.StringValue(id)
	m.DocumentJSON = types.StringValue(string(canonical))
	m.ETag = types.StringValue(out.header.Get("ETag"))
	m.ManagedAt = managedAtValue(out.header)
}

func managedAtValue(h interface{ Get(string) string }) types.String {
	if at := h.Get(headerManagedAt); at != "" {
		return types.StringValue(at)
	}
	return types.StringNull()
}

func adoptOrFalse(v types.Bool) types.Bool {
	if v.IsNull() || v.IsUnknown() {
		return types.BoolValue(false)
	}
	return v
}
