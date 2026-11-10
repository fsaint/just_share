package cli

import (
	"bufio"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/zalando/go-keyring"
)

const keyringService = "justshare"

// DefaultServer is used when nothing else is configured.
const DefaultServer = "http://localhost:8790"

func configDir() string {
	if d := os.Getenv("JS_CONFIG_DIR"); d != "" {
		return d
	}
	d, _ := os.UserConfigDir()
	return filepath.Join(d, "justshare")
}

// readConfig parses the minimal `key = "value"` config file.
func readConfig() map[string]string {
	out := map[string]string{}
	f, err := os.Open(filepath.Join(configDir(), "config.toml"))
	if err != nil {
		return out
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		k, v, ok := strings.Cut(sc.Text(), "=")
		if !ok || strings.HasPrefix(strings.TrimSpace(k), "#") {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"`)
	}
	return out
}

func writeConfig(cfg map[string]string) error {
	if err := os.MkdirAll(configDir(), 0o700); err != nil {
		return err
	}
	var b strings.Builder
	for k, v := range cfg {
		b.WriteString(k + " = \"" + v + "\"\n")
	}
	return os.WriteFile(filepath.Join(configDir(), "config.toml"), []byte(b.String()), 0o600)
}

func resolveServer(flag string) string {
	for _, s := range []string{flag, os.Getenv("JS_SERVER"), readConfig()["server"]} {
		if s != "" {
			return strings.TrimRight(s, "/")
		}
	}
	return DefaultServer
}

func keyringAccount(server string) string {
	if u, err := url.Parse(server); err == nil && u.Host != "" {
		return u.Host
	}
	return server
}

var errNoToken = errors.New("no API token: run `js token set` (create one on the server with `jsd token create`)")

// resolveToken: $JS_TOKEN, then the macOS Keychain, then the config file.
func resolveToken(server string) string {
	if t := os.Getenv("JS_TOKEN"); t != "" {
		return t
	}
	if os.Getenv("JS_NO_KEYCHAIN") == "" {
		if t, err := keyring.Get(keyringService, keyringAccount(server)); err == nil && t != "" {
			return t
		}
	}
	return readConfig()["token"]
}

// storeToken saves the token to the Keychain (falling back to the config file) and
// always records server in the config file, so later commands use it by default.
func storeToken(server, token string) (where string, err error) {
	cfg := readConfig()
	cfg["server"] = server
	where = filepath.Join(configDir(), "config.toml")
	if os.Getenv("JS_NO_KEYCHAIN") == "" {
		if err := keyring.Set(keyringService, keyringAccount(server), token); err == nil {
			delete(cfg, "token")
			return "Keychain", writeConfig(cfg)
		}
	}
	cfg["token"] = token
	return where, writeConfig(cfg)
}
