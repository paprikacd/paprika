package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

var savedQuerySpec = documentSpec{
	typeSuffix:  "insights_saved_query",
	collection:  "saved-queries",
	label:       "saved query",
	description: "A Paprika Insights saved query, managed by Terraform. The console shows it read only while it is managed.",
}

// NewSavedQueryResource returns paprika_insights_saved_query.
func NewSavedQueryResource() resource.Resource {
	return &managedResource{spec: savedQuerySpec}
}
