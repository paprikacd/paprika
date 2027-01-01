package auth

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"golang.org/x/crypto/bcrypt"
)

// BasicLoginRequest is the request body for basic auth login.
type BasicLoginRequest struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

// BasicLoginHandler returns an http.Handler that validates basic auth credentials
// and returns a self-signed token for subsequent API calls.
// POST /auth/basic-login
//
// onSignIn, when set, is told who signed in.
func BasicLoginHandler(cfg BasicAuthConfig, tokenSecret []byte, onSignIn SignInObserver) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		noStore(w)
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}

		// Validate content type.
		if r.Header.Get("Content-Type") != "application/json" {
			http.Error(w, "content-type must be application/json", http.StatusUnsupportedMediaType)
			return
		}

		req, status, msg := decodeBasicLoginRequest(w, r)
		if status != 0 {
			http.Error(w, msg, status)
			return
		}

		if !validateCredentials(req.Username, req.Password, cfg) {
			http.Error(w, "invalid credentials", http.StatusUnauthorized)
			return
		}

		person := basicLoginPrincipal(req.Username)
		// IssueTokenWithOptions (not the audience-less IssueToken) so this
		// token carries aud=paprika-api: BuildAuthenticator now requires that
		// audience strictly (see ConsoleAPIAudience), and a token with no aud
		// claim at all is rejected exactly like one minted for a different
		// audience would be. Without this, basic-auth login would keep
		// issuing tokens the console API can never again accept.
		token, err := IssueTokenWithOptions(TokenOptions{
			Subject:  person.Subject,
			Email:    person.Email,
			Name:     person.Name,
			Audience: ConsoleAPIAudience,
			Secret:   tokenSecret,
		})
		if err != nil {
			http.Error(w, "internal error", http.StatusInternalServerError)
			return
		}

		if onSignIn != nil {
			onSignIn(r.Context(), person)
		}

		resp := TokenResponse{
			IDToken:   token,
			ExpiresIn: int(tokenExpiry.Seconds()),
			TokenType: "Bearer",
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		//nolint:gosec // AccessToken is a session token, not a secret
		if err := json.NewEncoder(w).Encode(resp); err != nil {
			http.Error(w, fmt.Sprintf("encode response: %v", err), http.StatusInternalServerError)
		}
	}
}

// basicLoginPrincipal is who the login token names. Its group is the one
// principalFromClaims gives a token that carries no groups claim.
func basicLoginPrincipal(username string) *Principal {
	return &Principal{
		Subject:  username,
		Email:    username + "@paprika.cd",
		Name:     username,
		Groups:   []string{"users"},
		IssuedAt: time.Now(),
	}
}

func decodeBasicLoginRequest(w http.ResponseWriter, r *http.Request) (req *BasicLoginRequest, status int, msg string) {
	var decoded BasicLoginRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAuthRequestSize))
	if err := dec.Decode(&decoded); err != nil {
		var maxErr *http.MaxBytesError
		if errors.As(err, &maxErr) {
			return nil, http.StatusRequestEntityTooLarge, "request body too large"
		}
		return nil, http.StatusBadRequest, "invalid request body"
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, http.StatusBadRequest, "invalid request body"
	}
	if decoded.Username == "" || decoded.Password == "" {
		return nil, http.StatusBadRequest, "username and password are required"
	}
	return &decoded, 0, ""
}

func validateCredentials(username, password string, cfg BasicAuthConfig) bool {
	// Always execute bcrypt comparison even on username mismatch to avoid a
	// username-enumeration timing oracle.
	userMatch := subtle.ConstantTimeCompare([]byte(username), []byte(cfg.Username))
	passErr := bcrypt.CompareHashAndPassword([]byte(cfg.PasswordHash), []byte(password))
	return userMatch == 1 && passErr == nil
}
