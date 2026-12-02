package provider

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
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
	typed       bool // the resource also takes the typed form (dashboard_id, typed attributes and widget blocks)
}

// managedResource is the lifecycle of one managed document kind. Each write carries the ownership headers.
type managedResource struct {
	spec   documentSpec
	client *client
}

// documentFields are the attributes every managed document has. They are read and written one attribute at a time,
// so a resource with more attributes (the typed form) keeps its own through every request. In the typed form document
// is null: the typed attributes are the configuration, and document_json is the one whole-document view.
type documentFields struct {
	ID           types.String
	Document     types.String
	DocumentJSON types.String
	ETag         types.String
	ManagedAt    types.String
	Adopt        types.Bool
}

// attrReader is a configuration, plan or state that can be read one attribute at a time.
type attrReader interface {
	GetAttribute(context.Context, path.Path, any) diag.Diagnostics
}

// attrWriter is a plan or state that can be written one attribute at a time.
type attrWriter interface {
	SetAttribute(context.Context, path.Path, any) diag.Diagnostics
}

func readFields(ctx context.Context, src attrReader) (documentFields, diag.Diagnostics) {
	var f documentFields
	var diags diag.Diagnostics
	diags.Append(src.GetAttribute(ctx, path.Root("id"), &f.ID)...)
	diags.Append(src.GetAttribute(ctx, path.Root("document"), &f.Document)...)
	diags.Append(src.GetAttribute(ctx, path.Root("document_json"), &f.DocumentJSON)...)
	diags.Append(src.GetAttribute(ctx, path.Root("etag"), &f.ETag)...)
	diags.Append(src.GetAttribute(ctx, path.Root("managed_at"), &f.ManagedAt)...)
	diags.Append(src.GetAttribute(ctx, path.Root("adopt"), &f.Adopt)...)
	return f, diags
}

func writeFields(ctx context.Context, dst attrWriter, f *documentFields) diag.Diagnostics {
	var diags diag.Diagnostics
	diags.Append(dst.SetAttribute(ctx, path.Root("id"), f.ID)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("document"), f.Document)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("document_json"), f.DocumentJSON)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("etag"), f.ETag)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("managed_at"), f.ManagedAt)...)
	diags.Append(dst.SetAttribute(ctx, path.Root("adopt"), f.Adopt)...)
	return diags
}

func (r *managedResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.spec.typeSuffix
}

func (r *managedResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	attrs := map[string]schema.Attribute{
		"id": schema.StringAttribute{
			Computed:    true,
			Description: "The id the document names.",
		},
		"document": schema.StringAttribute{
			Optional:    true,
			Computed:    true,
			Description: "The document as JSON or YAML. Rows are compiled into layouts. Set this or the typed form, not both.",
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
	}
	s := schema.Schema{Description: r.spec.description, Attributes: attrs}
	if r.spec.typed {
		for name, a := range typedSchemaAttributes() {
			attrs[name] = a
		}
		s.Blocks = typedSchemaBlocks()
	}
	resp.Schema = s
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

// ValidateConfig checks each free-form value on its own, whatever else is unknown, and then the form as a whole.
func (r *managedResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var doc types.String
	resp.Diagnostics.Append(req.Config.GetAttribute(ctx, path.Root("document"), &doc)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if r.spec.typed {
		resp.Diagnostics.Append(checkFreeFormConfig(ctx, &req.Config)...)
		if resp.Diagnostics.HasError() {
			return
		}
		typed, diags := typedFormUsed(ctx, &req.Config)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		if typed {
			r.validateTyped(ctx, &req.Config, doc, resp)
			return
		}
	}
	if doc.IsUnknown() {
		return
	}
	if doc.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Missing document",
			"Set document to the JSON or YAML text of the "+r.spec.label+".")
		return
	}
	if _, _, err := canonicalText(doc.ValueString()); err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
	}
}

// validateTyped checks the typed form: dashboard_id is required, document is not also set, and the typed values make
// a document. The free-form values were checked already.
func (r *managedResource) validateTyped(ctx context.Context, src attrReader, doc types.String, resp *resource.ValidateConfigResponse) {
	if !doc.IsNull() {
		resp.Diagnostics.AddError("Both document and the typed form are set",
			"Set either document, or dashboard_id with the typed attributes and widget blocks, not both.")
		return
	}
	var id types.String
	resp.Diagnostics.Append(src.GetAttribute(ctx, path.Root("dashboard_id"), &id)...)
	if resp.Diagnostics.HasError() {
		return
	}
	if id.IsNull() {
		resp.Diagnostics.AddAttributeError(path.Root("dashboard_id"), "Missing dashboard_id",
			"The typed form needs dashboard_id, the id of the dashboard.")
		return
	}
	if _, err := buildTypedDocument(ctx, src); err != nil && !errors.Is(err, errUnknownValue) {
		resp.Diagnostics.AddError("Invalid typed form", err.Error())
	}
}

// ModifyPlan compares the configured document with the saved one as JSON values. When they are equal, the plan keeps
// the prior document text, its ETag and its managed time, so a formatting-only change plans nothing. A changed id
// forces replacement. In the typed form the document is built from the typed values and is not planned as text.
func (r *managedResource) ModifyPlan(ctx context.Context, req resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) { //nolint:gocritic // the framework interface fixes this signature
	if req.Plan.Raw.IsNull() {
		return
	}
	text, typed, ok := r.planForm(ctx, &req, resp)
	if !ok {
		return
	}
	plan, diags := readFields(ctx, &resp.Plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	doc := plan.Document
	if typed {
		doc = types.StringValue(text)
	}
	if doc.IsUnknown() || doc.IsNull() {
		return
	}
	canonical, id, err := canonicalText(doc.ValueString())
	if err != nil {
		resp.Diagnostics.AddAttributeError(path.Root("document"), "Invalid document", err.Error())
		return
	}
	plan.ID = types.StringValue(id)
	plan.DocumentJSON = types.StringValue(canonical)
	if !req.State.Raw.IsNull() {
		state, diags := readFields(ctx, &req.State)
		resp.Diagnostics.Append(diags...)
		if resp.Diagnostics.HasError() {
			return
		}
		planAgainstState(&plan, &state, id, canonical, resp)
	}
	resp.Diagnostics.Append(writeFields(ctx, &resp.Plan, &plan)...)
}

// planForm plans the free-form attributes, and in the typed form the id and a null document. It returns the typed
// document text when every value is known, and ok false when the plan must stop here.
func (r *managedResource) planForm(ctx context.Context, req *resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) (text string, typed, ok bool) {
	if !r.spec.typed {
		return "", false, true
	}
	// The configuration decides the form: a computed attribute with a null configured value is unknown in the plan.
	typed, diags := typedFormUsed(ctx, &req.Config)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return "", false, false
	}
	// Every form plans its free-form attributes, so an unset one plans null and never stays unknown.
	var prior attrReader
	if !req.State.Raw.IsNull() {
		prior = &req.State
	}
	resp.Diagnostics.Append(planTypedFields(ctx, &req.Config, prior, &resp.Plan)...)
	if resp.Diagnostics.HasError() || !typed {
		return "", false, !resp.Diagnostics.HasError()
	}
	resp.Diagnostics.Append(planTypedID(ctx, req, resp)...)
	resp.Diagnostics.Append(resp.Plan.SetAttribute(ctx, path.Root("document"), types.StringNull())...)
	if resp.Diagnostics.HasError() {
		return "", true, false
	}
	text, err := buildTypedDocument(ctx, &resp.Plan)
	if errors.Is(err, errUnknownValue) {
		return "", true, false
	}
	if err != nil {
		resp.Diagnostics.AddError("Invalid typed form", err.Error())
		return "", true, false
	}
	return text, true, true
}

// planTypedID plans id as dashboard_id as soon as dashboard_id is known, even when the rest of the document waits for
// apply. A change of that id replaces the dashboard.
func planTypedID(ctx context.Context, req *resource.ModifyPlanRequest, resp *resource.ModifyPlanResponse) diag.Diagnostics {
	var diags diag.Diagnostics
	var dashboardID types.String
	diags.Append(req.Config.GetAttribute(ctx, path.Root("dashboard_id"), &dashboardID)...)
	if diags.HasError() || dashboardID.IsNull() || dashboardID.IsUnknown() {
		return diags
	}
	if !req.State.Raw.IsNull() {
		var stateID types.String
		diags.Append(req.State.GetAttribute(ctx, path.Root("id"), &stateID)...)
		if diags.HasError() {
			return diags
		}
		if !stateID.IsNull() && stateID.ValueString() != dashboardID.ValueString() {
			resp.RequiresReplace = append(resp.RequiresReplace, path.Root("id"))
		}
	}
	diags.Append(resp.Plan.SetAttribute(ctx, path.Root("id"), dashboardID)...)
	return diags
}

// planAgainstState applies the rules that compare a plan with the prior state.
func planAgainstState(plan, state *documentFields, id, canonical string, resp *resource.ModifyPlanResponse) {
	if !state.ID.IsNull() && state.ID.ValueString() != id {
		resp.RequiresReplace = append(resp.RequiresReplace, path.Root("id"))
	}
	if sameAsSaved(state, canonical) && plan.Adopt.Equal(state.Adopt) {
		plan.Document = state.Document
		plan.ETag = state.ETag
		plan.ManagedAt = state.ManagedAt
		// The prior state holds no managed time from this configuration, so the document was released or taken over.
		// The write that takes ownership back is planned even though the document is equal; its ETag and managed time
		// come from that write.
		if state.ManagedAt.IsNull() {
			plan.ETag = types.StringUnknown()
			plan.ManagedAt = types.StringUnknown()
		}
	}
}

// sameAsSaved says whether the prior state holds the canonical document.
func sameAsSaved(state *documentFields, canonical string) bool {
	return !state.DocumentJSON.IsNull() && state.DocumentJSON.ValueString() == canonical
}

func (r *managedResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	resource.ImportStatePassthroughID(ctx, path.Root("id"), req, resp)
}

// requestBody is the JSON a write sends and the id it is written under: the typed values in the typed form, else the
// document text.
func (r *managedResource) requestBody(ctx context.Context, src attrReader, f *documentFields) (body []byte, id string, err error) {
	text := f.Document.ValueString()
	if !r.spec.typed {
		return documentBody(f.Document)
	}
	typed, diags := typedFormUsed(ctx, src)
	if diags.HasError() {
		return nil, "", fmt.Errorf("read the configuration: %s", diags[0].Detail())
	}
	if typed {
		built, err := buildTypedDocument(ctx, src)
		if err != nil {
			return nil, "", err
		}
		text = built
	}
	return documentBody(types.StringValue(text))
}

func (r *managedResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) { //nolint:gocritic // the framework interface fixes this signature
	plan, diags := readFields(ctx, &req.Plan)
	resp.Diagnostics.Append(diags...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, id, err := r.requestBody(ctx, &req.Plan, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid document", err.Error())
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
	applyWrite(&plan, out, body, id, r.client.source)
	resp.State.Raw = req.Plan.Raw.Copy()
	resp.Diagnostics.Append(writeFields(ctx, &resp.State, &plan)...)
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
	state, diags := readFields(ctx, &req.State)
	resp.Diagnostics.Append(diags...)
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
	resp.State.Raw = req.State.Raw.Copy()
	previous := state.DocumentJSON
	refreshFromServer(&state, out, canonical, r.client.source)
	r.readFromServer(ctx, &req.State, &resp.State, &state, previous, out, canonical, &resp.Diagnostics)
	if resp.Diagnostics.HasError() {
		return
	}
	resp.Diagnostics.Append(writeFields(ctx, &resp.State, &state)...)
}

// readFromServer updates the state from the server's document. A changed dashboard in the typed form takes the typed
// values the server holds; otherwise the document text is taken, when it no longer holds the saved document.
func (r *managedResource) readFromServer(ctx context.Context, prior attrReader, next attrWriter, state *documentFields, previous types.String, out *apiResponse, canonical []byte, diags *diag.Diagnostics) {
	typed, typedDiags := r.isTyped(ctx, prior)
	diags.Append(typedDiags...)
	if diags.HasError() {
		return
	}
	if !typed {
		if err := takeSavedText(state, out.body, canonical); err != nil {
			diags.AddError("Read failed", err.Error())
		}
		return
	}
	// The document stays null in this form; the typed values are the configuration.
	if previous.IsNull() || previous.ValueString() != string(canonical) {
		if err := setTypedFromDocument(ctx, next, out.body); err != nil {
			diags.AddError("Read failed", err.Error())
		}
	}
}

// isTyped says whether this resource is the typed form in the given state.
func (r *managedResource) isTyped(ctx context.Context, src attrReader) (bool, diag.Diagnostics) {
	if !r.spec.typed {
		return false, nil
	}
	return typedFormUsed(ctx, src)
}

// takeSavedText sets the document text from the server when the configured text no longer holds the saved document.
// A document changed outside Terraform, or imported, is taken as the saved text, so the next plan shows the difference.
func takeSavedText(state *documentFields, body, canonical []byte) error {
	if savedTextMatches(state.Document, string(canonical)) {
		return nil
	}
	text, err := indentedDocument(body)
	if err != nil {
		return err
	}
	state.Document = types.StringValue(text)
	return nil
}

// refreshFromServer copies what the server holds into the state.
func refreshFromServer(state *documentFields, out *apiResponse, canonical []byte, source string) {
	state.DocumentJSON = types.StringValue(string(canonical))
	state.ETag = types.StringValue(out.header.Get("ETag"))
	state.ManagedAt = managedAtValue(out.header, source)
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
	plan, diags := readFields(ctx, &req.Plan)
	resp.Diagnostics.Append(diags...)
	state, stateDiags := readFields(ctx, &req.State)
	resp.Diagnostics.Append(stateDiags...)
	if resp.Diagnostics.HasError() {
		return
	}
	body, id, err := r.requestBody(ctx, &req.Plan, &plan)
	if err != nil {
		resp.Diagnostics.AddError("Invalid document", err.Error())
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
	applyWrite(&plan, out, body, id, r.client.source)
	resp.State.Raw = req.Plan.Raw.Copy()
	resp.Diagnostics.Append(writeFields(ctx, &resp.State, &plan)...)
}

func (r *managedResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) { //nolint:gocritic // the framework interface fixes this signature
	state, diags := readFields(ctx, &req.State)
	resp.Diagnostics.Append(diags...)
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

// documentBody turns the configured text into the JSON a write sends, with its rows compiled and its key order kept,
// and the id it is written under.
func documentBody(doc types.String) (body []byte, id string, err error) {
	_, id, err = canonicalText(doc.ValueString())
	if err != nil {
		return nil, "", err
	}
	raw, err := ParseDocument(doc.ValueString())
	if err != nil {
		return nil, "", err
	}
	return raw, id, nil
}

// refusal turns a write's response into an error, or nil for a success. A 409 carries the server's own text. A 412
// is the ETag rule: on create it means the document exists; on update and delete it means it changed since the read.
func (r *managedResource) refusal(out *apiResponse, id, action string) error {
	switch {
	case out.status >= 200 && out.status < 300:
		return nil
	case out.status == 409:
		return errors.New(withAdoptHint(serverError(out)))
	case out.status == 412 && action == "create":
		return fmt.Errorf("%s %q already exists: set adopt = true to take it over, or import it with terraform import", r.spec.label, id)
	case out.status == 412:
		return fmt.Errorf("%s %q changed on the server since the last refresh; run terraform plan again to read it", r.spec.label, id)
	default:
		return fmt.Errorf("%s %q: %s", r.spec.label, id, serverError(out))
	}
}

// withAdoptHint adds a second sentence to a refusal that ends by asking for adopt, so the way out is named on the
// resource that was refused.
func withAdoptHint(message string) string {
	if strings.HasSuffix(message, "adopt it to take it over") {
		return message + ". Set adopt = true on this resource to take it over."
	}
	return message
}

// applyWrite sets the computed attributes from the server's answer to a write.
func applyWrite(f *documentFields, out *apiResponse, sent []byte, id, source string) {
	saved := sent
	if len(out.body) > 0 {
		saved = out.body
	}
	canonical, err := canonicalBytes(saved)
	if err != nil {
		canonical = sent
	}
	f.ID = types.StringValue(id)
	f.DocumentJSON = types.StringValue(string(canonical))
	f.ETag = types.StringValue(out.header.Get("ETag"))
	f.ManagedAt = managedAtValue(out.header, source)
}

// managedAtValue is the managed time of a document this configuration manages: the response must name terraform as
// the manager and this configuration's source. A document released or taken over by anyone else has no managed time
// here, so the plan writes it again.
func managedAtValue(h http.Header, source string) types.String {
	if h.Get(headerManagedBy) != managerTerraform || h.Get(headerManagedSource) != source {
		return types.StringNull()
	}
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
