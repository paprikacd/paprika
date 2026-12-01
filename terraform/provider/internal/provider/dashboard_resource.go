package provider

import "github.com/hashicorp/terraform-plugin-framework/resource"

var dashboardSpec = documentSpec{
	typeSuffix:  "insights_dashboard",
	collection:  "dashboards",
	label:       "dashboard",
	description: "A Paprika Insights dashboard, managed by Terraform. The console shows it read only while it is managed.",
}

// NewDashboardResource returns paprika_insights_dashboard.
func NewDashboardResource() resource.Resource {
	return &managedResource{spec: dashboardSpec}
}
