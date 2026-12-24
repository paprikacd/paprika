package observabilitygateway

import (
	"net/http"
	"net/url"
)

// consoleConsentPath is the console's consent page. It asks the same question,
// in the same words, for every surface an agent can connect to;
// ui/src/app/mcp/consent maps surface=observe to this gateway's endpoints.
const consoleConsentPath = "/mcp/consent/"

// ConsentHandler sends the browser from <routePrefix>/consent, where GET
// <routePrefix>/authorize points it, to the console's consent page. The console
// is always on the same origin: signing in to approve anything needs it.
//
// Only the opaque rid travels on. The page reads what it stands for from
// <routePrefix>/authorize/pending and answers through
// <routePrefix>/authorize/consent, both of which check the console session.
func ConsentHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		rid := r.URL.Query().Get("rid")
		if rid == "" {
			http.Error(w, "missing rid", http.StatusBadRequest)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		http.Redirect(w, r, consoleConsentPath+"?"+url.Values{"surface": {"observe"}, "rid": {rid}}.Encode(), http.StatusFound)
	})
}
