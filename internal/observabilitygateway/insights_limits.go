package observabilitygateway

import "github.com/benebsworth/paprika/internal/insights"

// insightsDashboardWidgetLimit keeps gateway reads and edits on the public
// Insights document limit rather than drifting to an independent local cap.
const insightsDashboardWidgetLimit = insights.MaxDashboardWidgets
