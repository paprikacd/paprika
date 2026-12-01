package provider

import (
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// The provider falls back to the sign-in of the Paprika CLI when the configuration names none. The CLI keeps it in
// <home>/.paprika/config.yaml, which paprika login writes. Only the keys of cliConfig are read.
const (
	cliConfigDirName  = ".paprika"
	cliConfigFileName = "config.yaml"
)

// cliConfig is the part of the CLI's configuration file the provider reads. Other keys are ignored.
type cliConfig struct {
	Server         string    `yaml:"server"`
	Username       string    `yaml:"username"`
	Password       string    `yaml:"password"`
	Token          string    `yaml:"token"`
	TokenExpiresAt time.Time `yaml:"tokenExpiresAt"`
}

// credentials is the sign-in one client sends: a bearer token, or else a username and password sent as basic
// credentials. It is held the way the token always was, and never printed.
type credentials struct {
	token    string
	username string
	password string
}

// cliConfigPath is the CLI's configuration file in the home directory, or "" when there is no home directory.
func cliConfigPath() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, cliConfigDirName, cliConfigFileName)
}

// readCLIConfig reads the file at path. A missing file, or no path, is an empty configuration. A file that cannot be
// parsed is an error that names the file and not its content: the parser's own message can quote a value, and the
// file holds credentials.
func readCLIConfig(path string) (cliConfig, error) {
	if path == "" {
		return cliConfig{}, nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- the path is the CLI configuration file in the user's home directory.
	if errors.Is(err, fs.ErrNotExist) {
		return cliConfig{}, nil
	}
	if err != nil {
		return cliConfig{}, fmt.Errorf("the Paprika CLI configuration %s cannot be read: %w", path, err)
	}
	var cfg cliConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return cliConfig{}, fmt.Errorf("the Paprika CLI configuration %s cannot be parsed", path)
	}
	return cfg, nil
}

// signInFileName names the CLI configuration file in a message.
func signInFileName(path string) string {
	if path == "" {
		return "~/" + cliConfigDirName + "/" + cliConfigFileName
	}
	return path
}

// resolveEndpoint picks the server: the endpoint attribute, else PAPRIKA_SERVER, else the server the CLI configuration
// names. An empty value counts as not set.
func resolveEndpoint(attr, signInPath string, file *cliConfig) (string, error) {
	if attr != "" {
		return attr, nil
	}
	if env := os.Getenv(envServer); env != "" {
		return env, nil
	}
	if file.Server != "" {
		return file.Server, nil
	}
	return "", errors.New("set endpoint in the provider block, the " + envServer + " environment variable, or server in " + signInFileName(signInPath))
}

// resolveCredentials picks the sign-in for the endpoint in use: the token attribute, else PAPRIKA_TOKEN, else the CLI
// configuration's token, else its username and password. The configuration's sign-in is used only when the endpoint
// is the server the configuration names. An expired sign-in in the configuration is an error.
func resolveCredentials(now time.Time, endpoint, tokenAttr, signInPath string, file *cliConfig) (credentials, error) {
	if token := firstSet(tokenAttr, os.Getenv(envToken)); token != "" {
		return credentials{token: token}, nil
	}
	if !sameServer(endpoint, file.Server) {
		return credentials{}, nil
	}
	if file.Token != "" {
		if !file.TokenExpiresAt.IsZero() && now.After(file.TokenExpiresAt) {
			return credentials{}, fmt.Errorf("the sign-in in %s expired at %s; run `paprika login` again",
				signInFileName(signInPath), file.TokenExpiresAt.UTC().Format(time.RFC3339))
		}
		return credentials{token: file.Token}, nil
	}
	if file.Username != "" && file.Password != "" {
		return credentials{username: file.Username, password: file.Password}, nil
	}
	return credentials{}, nil
}

// sameServer says whether two URLs name the same server: the same scheme, host and port, with the port taken as its
// default when none is written. Paths, trailing slashes and user information do not matter. An unparsable or empty
// URL names no server.
func sameServer(a, b string) bool {
	if a == "" || b == "" {
		return false
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Scheme == "" || ua.Host == "" || ub.Host == "" {
		return false
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) &&
		strings.EqualFold(ua.Hostname(), ub.Hostname()) &&
		effectivePort(ua) == effectivePort(ub)
}

// effectivePort is the port a URL reaches: the one it writes, else the default of its scheme.
func effectivePort(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// firstSet returns the first value that is not empty.
func firstSet(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}
