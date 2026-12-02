package provider

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/terraform"
)

const (
	signInServerA = "https://a.example"
	signInServerB = "https://b.example"
	fileToken     = "file-token-value"
	fileUser      = "file-user-name"
	filePassword  = "file-password-value"
)

// writeCLIConfigFile writes the CLI configuration file under home and returns the home directory.
func writeCLIConfigFile(t *testing.T, home, content string) {
	t.Helper()
	dir := filepath.Join(home, ".paprika")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.yaml"), []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCLIConfigPathIsUnderHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	want := filepath.Join(home, ".paprika", "config.yaml")
	if got := cliConfigPath(); got != want {
		t.Fatalf("cliConfigPath() = %q, want %q", got, want)
	}
}

func TestReadCLIConfigMissingFileIsEmpty(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	cfg, err := readCLIConfig(cliConfigPath())
	if err != nil {
		t.Fatalf("a missing file is an error: %v", err)
	}
	if cfg != (cliConfig{}) {
		t.Fatalf("a missing file is not empty: %+v", cfg)
	}
	if cfg, err := readCLIConfig(""); err != nil || cfg != (cliConfig{}) {
		t.Fatalf("no path should read as empty, got %+v, %v", cfg, err)
	}
}

func TestReadCLIConfigReadsOnlyItsKeys(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	writeCLIConfigFile(t, home, `server: https://a.example
namespace: team-one
username: someone
password: pw
token: tok
tokenExpiresAt: 2026-12-03T10:00:00Z
somethingElse: [1, 2]
`)
	cfg, err := readCLIConfig(cliConfigPath())
	if err != nil {
		t.Fatal(err)
	}
	want := time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)
	if cfg.Server != signInServerA || cfg.Username != "someone" || cfg.Password != "pw" || cfg.Token != "tok" || !cfg.TokenExpiresAt.Equal(want) {
		t.Fatalf("keys read wrongly: %+v", cfg)
	}
}

func TestReadCLIConfigUnparsableNamesTheFileNotItsContent(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := cliConfigPath()
	for _, content := range []string{
		"token: [secret-unclosed-value\n",
		"tokenExpiresAt: secret-when-value\n",
	} {
		writeCLIConfigFile(t, home, content)
		_, err := readCLIConfig(path)
		if err == nil {
			t.Fatalf("an unparsable file was read without error: %q", content)
		}
		if !strings.Contains(err.Error(), path) {
			t.Errorf("the error does not name the file: %v", err)
		}
		if strings.Contains(err.Error(), "secret-") {
			t.Errorf("the error prints the file's content: %v", err)
		}
	}
}

// TestResolveSignIn is the order of the sign-in: attribute, environment, then the CLI configuration file, which is
// used only for the server it names.
func TestResolveSignIn(t *testing.T) {
	now := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	past := now.Add(-time.Hour)
	future := now.Add(time.Hour)
	const signInPath = "/work/home/.paprika/config.yaml"

	cases := []struct {
		name         string
		endpointAttr string
		tokenAttr    string
		envServer    string
		envToken     string
		file         cliConfig
		wantEndpoint string
		wantCreds    credentials
		wantErr      string
	}{
		{
			name:         "the attributes beat the environment and the file",
			endpointAttr: signInServerA, tokenAttr: "attr-token",
			envServer: signInServerB, envToken: "env-token",
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: "attr-token"},
		},
		{
			name:      "the environment beats the file",
			envServer: signInServerA, envToken: "env-token",
			file:         cliConfig{Server: signInServerB, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: "env-token"},
		},
		{
			name:         "the file names the endpoint when neither attribute nor environment does",
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:         "the file token is used for the server it names",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:         "the file credentials are not used for another server",
			endpointAttr: signInServerB,
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerB,
		},
		{
			name:         "a file without a server sends no file credentials",
			endpointAttr: signInServerA,
			file:         cliConfig{Token: fileToken},
			wantEndpoint: signInServerA,
		},
		{
			name:         "a trailing slash, the default port and the case of the scheme do not change the server",
			endpointAttr: "https://a.example:443/api/",
			file:         cliConfig{Server: "HTTPS://A.EXAMPLE/", Token: fileToken},
			wantEndpoint: "https://a.example:443/api/", wantCreds: credentials{token: fileToken},
		},
		{
			name:         "a different scheme is a different server",
			endpointAttr: "http://a.example",
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: "http://a.example",
		},
		{
			name:         "the username and password are the fallback",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Username: fileUser, Password: filePassword},
			wantEndpoint: signInServerA, wantCreds: credentials{username: fileUser, password: filePassword},
		},
		{
			name:         "the file token beats the file username and password",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Token: fileToken, Username: fileUser, Password: filePassword},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:         "a username and password from another server are not sent",
			endpointAttr: signInServerB,
			file:         cliConfig{Server: signInServerA, Username: fileUser, Password: filePassword},
			wantEndpoint: signInServerB,
		},
		{
			name:         "a username without a password is not a sign-in",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Username: fileUser},
			wantEndpoint: signInServerA,
		},
		{
			name:         "an expired sign-in for the same server is an error",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Token: fileToken, TokenExpiresAt: past},
			wantEndpoint: signInServerA,
			wantErr:      "the sign-in in " + signInPath + " expired at 2026-12-02T08:00:00Z; run `paprika login` again",
		},
		{
			name:         "an expired sign-in for another server is not an error",
			endpointAttr: signInServerB,
			file:         cliConfig{Server: signInServerA, Token: fileToken, TokenExpiresAt: past},
			wantEndpoint: signInServerB,
		},
		{
			name:         "an expired sign-in does not block an attribute token",
			endpointAttr: signInServerA, tokenAttr: "attr-token",
			file:         cliConfig{Server: signInServerA, Token: fileToken, TokenExpiresAt: past},
			wantEndpoint: signInServerA, wantCreds: credentials{token: "attr-token"},
		},
		{
			name:         "a sign-in that has not expired is used",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Token: fileToken, TokenExpiresAt: future},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:         "an empty expiry is no expiry",
			endpointAttr: signInServerA,
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:      "an empty environment variable counts as not set",
			envServer: "", envToken: "",
			file:         cliConfig{Server: signInServerA, Token: fileToken},
			wantEndpoint: signInServerA, wantCreds: credentials{token: fileToken},
		},
		{
			name:    "no endpoint anywhere is an error that names the file",
			wantErr: "server in " + signInPath,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(envServer, c.envServer)
			t.Setenv(envToken, c.envToken)
			endpoint, err := resolveEndpoint(c.endpointAttr, signInPath, &c.file)
			var creds credentials
			if err == nil {
				creds, err = resolveCredentials(now, endpoint, c.tokenAttr, signInPath, &c.file)
			}
			switch {
			case c.wantErr != "":
				if err == nil || !strings.Contains(err.Error(), c.wantErr) {
					t.Fatalf("error = %v, want it to contain %q", err, c.wantErr)
				}
			case err != nil:
				t.Fatalf("unexpected error: %v", err)
			}
			if err != nil {
				for _, secret := range []string{fileToken, fileUser, filePassword, "attr-token", "env-token"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("a credential appears in the error: %v", err)
					}
				}
				return
			}
			if endpoint != c.wantEndpoint {
				t.Errorf("endpoint = %q, want %q", endpoint, c.wantEndpoint)
			}
			if creds != c.wantCreds {
				t.Errorf("credentials = %+v, want %+v", creds, c.wantCreds)
			}
		})
	}
}

// TestClientSendsBasicCredentials: a username and password reach the server as basic credentials, and not as a token.
func TestClientSendsBasicCredentials(t *testing.T) {
	var got string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Get("Authorization")
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)

	c := newClient(srv.URL, credentials{username: fileUser, password: filePassword}, ownSource)
	if _, err := c.get(context.Background(), dashboardKind, "checkout-health"); err != nil {
		t.Fatal(err)
	}
	want := "Basic " + base64.StdEncoding.EncodeToString([]byte(fileUser+":"+filePassword))
	if got != want {
		t.Fatalf("Authorization = %q, want %q", got, want)
	}
}

// TestClientErrorsNameNoCredential: a request that fails names the request, never the credentials.
func TestClientErrorsNameNoCredential(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	endpoint := srv.URL
	srv.Close()

	c := newClient(endpoint, credentials{username: fileUser, password: filePassword}, ownSource)
	_, err := c.get(context.Background(), dashboardKind, "checkout-health")
	if err == nil {
		t.Fatal("a closed server answered")
	}
	for _, secret := range []string{fileUser, filePassword} {
		if strings.Contains(err.Error(), secret) {
			t.Fatalf("a credential appears in the error: %v", err)
		}
	}
}

// TestSignInFromCLIConfigIsUsed: with no token and no endpoint in the provider block, the CLI sign-in of the home
// directory names the server and sends its token.
func TestSignInFromCLIConfigIsUsed(t *testing.T) {
	requireAcceptance(t)
	srv := newFakeServer(t)
	home := t.TempDir()
	writeCLIConfigFile(t, home, fmt.Sprintf("server: %s\ntoken: %s\n", srv.URL(), fileToken))
	t.Setenv("HOME", home)
	t.Setenv(envServer, "")
	t.Setenv(envToken, "")

	config := fmt.Sprintf(`
provider "paprika" {
  managed_source = %q
}

resource "paprika_insights_dashboard" "checkout" {
  document = %q
}
`, ownSource, checkoutJSON)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		ErrorCheck: func(err error) error {
			if err != nil && strings.Contains(err.Error(), fileToken) {
				t.Errorf("the token appears in an error: %v", err)
			}
			return err
		},
		Steps: []resource.TestStep{{
			Config: config,
			Check: func(st *terraform.State) error {
				if strings.Contains(st.String(), fileToken) {
					return errors.New("the token from the CLI configuration reached the state")
				}
				puts := requestsTo(srv.recorded(), "PUT", "/api/insights/dashboards/checkout-health")
				if len(puts) != 1 {
					return fmt.Errorf("want one PUT, got %d", len(puts))
				}
				if got := puts[0].Header.Get("Authorization"); got != "Bearer "+fileToken {
					return fmt.Errorf("Authorization = %q, want the CLI token as a bearer token", got)
				}
				return nil
			},
		}},
	})
}

// TestSignInFromCLIConfigIsNotSentToAnotherServer: the endpoint names server B, the CLI configuration names server A
// with a token. The request to B carries no Authorization header, and A receives nothing.
func TestSignInFromCLIConfigIsNotSentToAnotherServer(t *testing.T) {
	requireAcceptance(t)
	named := newFakeServer(t)
	other := newFakeServer(t)
	home := t.TempDir()
	writeCLIConfigFile(t, home, fmt.Sprintf("server: %s\ntoken: %s\n", named.URL(), fileToken))
	t.Setenv("HOME", home)
	t.Setenv(envServer, "")
	t.Setenv(envToken, "")

	config := fmt.Sprintf(`
provider "paprika" {
  endpoint       = %q
  managed_source = %q
}

resource "paprika_insights_dashboard" "checkout" {
  document = %q
}
`, other.URL(), ownSource, checkoutJSON)

	resource.Test(t, resource.TestCase{
		ProtoV6ProviderFactories: testProviderFactories,
		Steps: []resource.TestStep{{
			Config: config,
			Check: func(*terraform.State) error {
				if n := len(named.recorded()); n != 0 {
					return fmt.Errorf("the server named in the CLI configuration received %d requests", n)
				}
				puts := requestsTo(other.recorded(), "PUT", "/api/insights/dashboards/checkout-health")
				if len(puts) != 1 {
					return fmt.Errorf("want one PUT to the endpoint, got %d", len(puts))
				}
				if got := puts[0].Header.Get("Authorization"); got != "" {
					return fmt.Errorf("the CLI sign-in was sent to another server: %q", got)
				}
				return nil
			},
		}},
	})
}
