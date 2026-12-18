package admin

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// ReadMirrorConfig reads OLCRTC_SUB_MIRROR_* from the main instance env file
// (the file olcrtc-server.service loads via EnvironmentFile=, and which
// olcrtc-launcher reads to template-generate config.yaml).
func ReadMirrorConfig(configDir string) (enabled bool, provider, oauthToken, basePath string) {
	vals := ReadInstanceEnv(InstanceEnvPath(configDir, 0))
	// ponytail: accept both "true"/"false" (current) and "1"/"0" (1.9.41 legacy).
	enabled = vals["OLCRTC_SUB_MIRROR_ENABLED"] == "true" || vals["OLCRTC_SUB_MIRROR_ENABLED"] == "1"
	provider = vals["OLCRTC_SUB_MIRROR_PROVIDER"]
	oauthToken = vals["OLCRTC_SUB_MIRROR_YANDEX_OAUTH_TOKEN"]
	basePath = vals["OLCRTC_SUB_MIRROR_YANDEX_BASE_PATH"]
	return
}

// ReadMirrorProxy reads the SOCKS/HTTP proxy for mirror uploads
// (OLCRTC_SUB_MIRROR_PROXY, e.g. 127.0.0.1:40000 or socks5://127.0.0.1:40000).
// cloud-api.yandex.net is unreachable over the server's direct egress on the
// stand, so a mirror without a proxy times out instead of uploading.
func ReadMirrorProxy(configDir string) string {
	vals := ReadInstanceEnv(InstanceEnvPath(configDir, 0))
	return strings.TrimSpace(vals["OLCRTC_SUB_MIRROR_PROXY"])
}

// WriteMirrorConfig overlays the four OLCRTC_SUB_MIRROR_* keys into the main
// instance env file, preserving existing keys. The file is root:olcrtc 0640;
// we re-write through WriteInstanceEnv and re-apply 0640 since OAuth token is
// a credential.
//
// ponytail: writes "true"/"false" for ENABLED, not "1"/"0" — yaml.v3 parses
// `1` as int (not bool), which would fail SubscriptionMirror.Enabled unmarshal.
// Also strips surrounding quotes from oauthToken as defense against pasted
// quoted tokens that would break the launcher's YAML templating.
func WriteMirrorConfig(configDir string, enabled bool, provider, oauthToken, basePath string) error {
	p := InstanceEnvPath(configDir, 0)
	enabledVal := "false"
	if enabled {
		enabledVal = "true"
	}
	oauthToken = stripEnvQuotes(oauthToken)
	basePath = stripEnvQuotes(basePath)
	provider = stripEnvQuotes(provider)
	vals := map[string]string{
		"OLCRTC_SUB_MIRROR_ENABLED":              enabledVal,
		"OLCRTC_SUB_MIRROR_PROVIDER":             provider,
		"OLCRTC_SUB_MIRROR_YANDEX_OAUTH_TOKEN":   oauthToken,
		"OLCRTC_SUB_MIRROR_YANDEX_BASE_PATH":     basePath,
	}
	if err := WriteInstanceEnv(p, vals); err != nil {
		return err
	}
	return os.Chmod(p, 0640)
}

// stripEnvQuotes removes one matching pair of surrounding " or ' so that
// pasted quoted values don't end up double-quoted by the launcher template.
func stripEnvQuotes(s string) string {
	if len(s) < 2 {
		return s
	}
	first, last := s[0], s[len(s)-1]
	if (first == '"' && last == '"') || (first == '\'' && last == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// ReadAdminCredentials reads username and password from admin.env.
func ReadAdminCredentials(configDir string) (username, password string, err error) {
	f := filepath.Join(configDir, "admin.env")
	vals := ReadInstanceEnv(f)
	if u, ok := vals["OLCRTC_ADMIN_USER"]; ok {
		username = u
	} else {
		username = "admin"
	}
	if p, ok := vals["OLCRTC_ADMIN_PASS"]; ok {
		password = p
	} else if t, ok := vals["OLCRTC_ADMIN_TOKEN"]; ok {
		password = t
	} else {
		password = "admin"
	}
	return username, password, nil
}

// ReadAdminPort reads the admin port from admin.env.
func ReadAdminPort(configDir string) (int, error) {
	f := filepath.Join(configDir, "admin.env")
	s, err := readEnvValue(f, "OLCRTC_ADMIN_PORT")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(s)
}

// ReadAdminSubPublicURL reads the public subscription base URL from admin.env.
func ReadAdminSubPublicURL(configDir string) string {
	f := filepath.Join(configDir, "admin.env")
	vals := ReadInstanceEnv(f)
	return vals["OLCRTC_SUB_PUBLIC_URL"]
}

// WriteAdminEnv writes the admin environment file.
func WriteAdminEnv(configDir string, port int, username, password, domain string, subPort int, subPublicURL string) error {
	f := filepath.Join(configDir, "admin.env")
	if err := os.MkdirAll(configDir, 0755); err != nil {
		return err
	}

	// Preserve existing keys (such as OLCRTC_SUB_LISTEN and OLCRTC_ADMIN_TOKEN)
	// so changing credentials/domain/subscription URL does not break Caddy's
	// fixed loopback proxy target on restart.
	existing := ReadInstanceEnv(f)
	existing["OLCRTC_ADMIN_PORT"] = strconv.Itoa(port)
	existing["OLCRTC_ADMIN_USER"] = username
	existing["OLCRTC_ADMIN_PASS"] = password
	existing["OLCRTC_ADMIN_DOMAIN"] = domain
	existing["OLCRTC_SUB_PORT"] = strconv.Itoa(subPort)
	existing["OLCRTC_SUB_PUBLIC_URL"] = subPublicURL

	var sb strings.Builder
	for _, k := range []string{
		"OLCRTC_ADMIN_PORT",
		"OLCRTC_ADMIN_USER",
		"OLCRTC_ADMIN_PASS",
		"OLCRTC_ADMIN_DOMAIN",
		"OLCRTC_SUB_PORT",
		"OLCRTC_SUB_LISTEN",
		"OLCRTC_SUB_PUBLIC_URL",
		"OLCRTC_ADMIN_TOKEN",
	} {
		if v, ok := existing[k]; ok {
			fmt.Fprintf(&sb, "%s=%s\n", k, v)
			delete(existing, k)
		}
	}
	for k, v := range existing {
		fmt.Fprintf(&sb, "%s=%s\n", k, v)
	}
	return os.WriteFile(f, []byte(sb.String()), 0640)
}

// ReadInstanceEnv reads all values from an instance env file.
func ReadInstanceEnv(path string) map[string]string {
	vals := make(map[string]string)
	f, err := os.Open(path)
	if err != nil {
		return vals
	}
	defer func() { _ = f.Close() }()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		parts := strings.SplitN(line, "=", 2)
		if len(parts) == 2 {
			vals[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
		}
	}
	return vals
}

// WriteInstanceEnv writes key=value pairs to an instance env file.
func WriteInstanceEnv(path string, vals map[string]string) error {
	existing := ReadInstanceEnv(path)
	for k, v := range vals {
		existing[k] = v
	}

	var sb strings.Builder
	for k, v := range existing {
		fmt.Fprintf(&sb, "%s=%s\n", k, v)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(sb.String()), 0640)
}

// SetEnvValue sets a single key in an env file.
func SetEnvValue(path, key, value string) error {
	return WriteInstanceEnv(path, map[string]string{key: value})
}

// GetEnvValue reads a single key from an env file.
func GetEnvValue(path, key string) string {
	vals := ReadInstanceEnv(path)
	return vals[key]
}

// ListInstances returns all instance IDs (0 for main, plus extras).
func ListInstances(configDir string) ([]int, error) {
	var ids []int
	mainEnv := filepath.Join(configDir, "env")
	if _, err := os.Stat(mainEnv); err == nil {
		ids = append(ids, 0)
	}

	entries, err := os.ReadDir(configDir)
	if err != nil {
		return ids, nil
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		if n, err := strconv.Atoi(e.Name()); err == nil && n > 0 {
			envPath := filepath.Join(configDir, e.Name(), "env")
			if _, err := os.Stat(envPath); err == nil {
				ids = append(ids, n)
			}
		}
	}
	return ids, nil
}

// InstanceEnvPath returns the env file path for an instance.
func InstanceEnvPath(configDir string, id int) string {
	if id == 0 {
		return filepath.Join(configDir, "env")
	}
	return filepath.Join(configDir, fmt.Sprintf("%d", id), "env")
}

// InstanceKeyPath returns the key file path for an instance.
func InstanceKeyPath(configDir string, id int) string {
	if id == 0 {
		return filepath.Join(configDir, "key.hex")
	}
	return filepath.Join(configDir, fmt.Sprintf("%d", id), "key.hex")
}

// InstanceService returns the systemd service name for an instance.
func InstanceService(id int) string {
	if id == 0 {
		return "olcrtc-server.service"
	}
	return fmt.Sprintf("olcrtc-server@%d.service", id)
}

func readEnvValue(path, key string) (string, error) {
	vals := ReadInstanceEnv(path)
	v, ok := vals[key]
	if !ok {
		return "", fmt.Errorf("key %s not found in %s", key, path)
	}
	return v, nil
}
