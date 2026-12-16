package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	oidcFlowCookieName  = "paprika_oidc_flow"
	oidcFlowTTL         = 10 * time.Minute
	maxOIDCFlowEntries  = 4
	maxAuthReturnToLen  = 1024
	refreshRenewLeadTTL = 24 * time.Hour
)

type oidcFlowEntry struct {
	State        string `json:"state"`
	CodeVerifier string `json:"codeVerifier"`
	RedirectURI  string `json:"redirectUri"`
	ReturnTo     string `json:"returnTo,omitempty"`
	Provider     string `json:"provider,omitempty"`
	ExpiresAt    int64  `json:"expiresAt"`
}

func (o *OIDCAuthenticator) oidcFlowAAD() []byte {
	return []byte("paprika:oidc-login-flow:v1\x00" + o.issuer + "\x00" + o.oauth2Config.ClientID)
}

func (o *OIDCAuthenticator) providerLabel() string {
	if o.isGoogle() {
		return "google"
	}
	return "oidc"
}

func hasUnsafeReturnToChars(raw string) bool {
	for _, r := range raw {
		if r == '\\' || r <= 0x20 || r == 0x7f {
			return true
		}
	}
	pathPart := raw
	if idx := strings.IndexAny(raw, "?#"); idx >= 0 {
		pathPart = raw[:idx]
	}
	lowerPath := strings.ToLower(pathPart)
	return strings.Contains(lowerPath, "%2f") || strings.Contains(lowerPath, "%5c")
}

func isRelativeURL(parsed *url.URL) bool {
	return parsed.Scheme == "" && parsed.Host == "" && parsed.User == nil &&
		strings.HasPrefix(parsed.Path, "/") && !strings.HasPrefix(parsed.Path, "//")
}

func normalizeReturnToPath(parsed *url.URL) (string, bool) {
	if !isRelativeURL(parsed) {
		return "", false
	}
	decoded, err := url.PathUnescape(parsed.Path)
	if err != nil || strings.Contains(decoded, "..") {
		return "", false
	}
	trimmed := strings.TrimRight(decoded, "/")
	if isDisallowedReturnToPath(trimmed) {
		return "", false
	}
	if trimmed == "/observe/consent" {
		return "/observe/consent", true
	}
	if strings.HasSuffix(parsed.Path, "/") {
		return parsed.Path, true
	}
	return parsed.Path + "/", true
}

func isDisallowedReturnToPath(trimmed string) bool {
	return trimmed == "" ||
		trimmed == "/login" || strings.HasPrefix(trimmed, "/login/") ||
		trimmed == "/auth" || strings.HasPrefix(trimmed, "/auth/")
}

// sanitizeAuthReturnTo validates an optional same-origin relative return path
// for browser OIDC login flows, mirroring ui/src/lib/auth-return-to.ts.
func sanitizeAuthReturnTo(raw string) string {
	if raw == "" || len(raw) > maxAuthReturnToLen || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") {
		return ""
	}
	if hasUnsafeReturnToChars(raw) {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	normalizedPath, ok := normalizeReturnToPath(parsed)
	if !ok {
		return ""
	}
	out := normalizedPath
	if parsed.RawQuery != "" {
		out += "?" + parsed.RawQuery
	}
	if parsed.Fragment != "" {
		out += "#" + parsed.Fragment
	}
	return out
}

func (o *OIDCAuthenticator) decodeOIDCFlowCookie(value string) []oidcFlowEntry {
	if len(value) > maxSessionCookieSize {
		return nil
	}
	sealed, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(sealed) < o.sessions.aead.NonceSize() {
		return nil
	}
	nonceSize := o.sessions.aead.NonceSize()
	plain, err := o.sessions.aead.Open(nil, sealed[:nonceSize], sealed[nonceSize:], o.oidcFlowAAD())
	if err != nil {
		return nil
	}
	var entries []oidcFlowEntry
	if json.Unmarshal(plain, &entries) != nil {
		return nil
	}
	return entries
}

func (o *OIDCAuthenticator) filterLiveOIDCFlows(entries []oidcFlowEntry) []oidcFlowEntry {
	now := o.sessions.now().Unix()
	live := make([]oidcFlowEntry, 0, len(entries))
	for i := range entries {
		entry := entries[i]
		if entry.State != "" && entry.CodeVerifier != "" && entry.RedirectURI != "" && entry.ExpiresAt > now {
			live = append(live, entry)
		}
	}
	return live
}

func (o *OIDCAuthenticator) readOIDCFlows(r *http.Request) ([]oidcFlowEntry, bool) {
	if o.sessions == nil {
		return nil, false
	}
	cookie, err := r.Cookie(oidcFlowCookieName)
	if err != nil {
		return nil, false
	}
	return o.filterLiveOIDCFlows(o.decodeOIDCFlowCookie(cookie.Value)), true
}

func (o *OIDCAuthenticator) writeOIDCFlows(w http.ResponseWriter, entries []oidcFlowEntry) {
	if o.sessions == nil {
		return
	}
	if len(entries) == 0 {
		o.clearOIDCFlows(w)
		return
	}
	if len(entries) > maxOIDCFlowEntries {
		entries = entries[len(entries)-maxOIDCFlowEntries:]
	}
	for len(entries) > 0 {
		// #nosec G117 -- Immediately AES-GCM sealed before setting an HttpOnly cookie; no plaintext verifier leaves the server.
		plain, err := json.Marshal(entries)
		if err != nil {
			return
		}
		nonce := make([]byte, o.sessions.aead.NonceSize())
		if _, err := rand.Read(nonce); err != nil {
			return
		}
		value := base64.RawURLEncoding.EncodeToString(o.sessions.aead.Seal(nonce, nonce, plain, o.oidcFlowAAD()))
		if len(value) <= maxSessionCookieSize {
			expires := entries[len(entries)-1].ExpiresAt
			maxAge := int(expires - o.sessions.now().Unix())
			if maxAge < 1 {
				o.clearOIDCFlows(w)
				return
			}
			// #nosec G124 -- Secure matches EnableBrowserSessions' validated HTTPS/loopback callback policy.
			http.SetCookie(w, &http.Cookie{
				Name: oidcFlowCookieName, Value: value, Path: "/auth", HttpOnly: true,
				Secure: o.sessions.secure, SameSite: http.SameSiteLaxMode,
				Expires: time.Unix(expires, 0).UTC(), MaxAge: maxAge,
			})
			return
		}
		entries = entries[1:]
	}
}

func (o *OIDCAuthenticator) clearOIDCFlows(w http.ResponseWriter) {
	if o.sessions == nil {
		return
	}
	// #nosec G124 -- Match the issued cookie's Secure setting when expiring it; no credential is sent.
	http.SetCookie(w, &http.Cookie{
		Name: oidcFlowCookieName, Value: "", Path: "/auth", HttpOnly: true,
		Secure: o.sessions.secure, SameSite: http.SameSiteLaxMode,
		Expires: time.Unix(1, 0).UTC(), MaxAge: -1,
	})
}

func (o *OIDCAuthenticator) saveOIDCFlow(w http.ResponseWriter, r *http.Request, entry *oidcFlowEntry) {
	if o.sessions == nil || entry == nil {
		return
	}
	existing, _ := o.readOIDCFlows(r)
	saved := *entry
	saved.ExpiresAt = o.sessions.now().Add(oidcFlowTTL).Unix()
	existing = append(existing, saved)
	o.writeOIDCFlows(w, existing)
}

func (o *OIDCAuthenticator) consumeOIDCFlow(w http.ResponseWriter, r *http.Request, state, redirectURI string) (*oidcFlowEntry, bool) {
	if o.sessions == nil || state == "" {
		return nil, false
	}
	entries, hadCookie := o.readOIDCFlows(r)
	if !hadCookie {
		return nil, false
	}
	var matched *oidcFlowEntry
	remaining := make([]oidcFlowEntry, 0, len(entries))
	for i := range entries {
		entry := entries[i]
		if matched == nil &&
			subtle.ConstantTimeCompare([]byte(entry.State), []byte(state)) == 1 &&
			entry.RedirectURI == redirectURI {
			copied := entry
			matched = &copied
			continue
		}
		remaining = append(remaining, entry)
	}
	if matched != nil {
		o.writeOIDCFlows(w, remaining)
		return matched, true
	}
	if len(entries) == 0 {
		o.clearOIDCFlows(w)
	}
	return nil, false
}

var errInvalidLoginFlow = errors.New("login session not found or expired")
