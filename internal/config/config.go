// SPDX-License-Identifier: AGPL-3.0-only

// Package config loads the Tuplekit configuration from a TOML file and
// environment variables. Environment variables win over the file.
package config

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// DefaultPath is where the native package installs the configuration file.
const DefaultPath = "/etc/tuplekit/config.toml"

// Duration is a time.Duration that reads values like "30m" from TOML.
type Duration struct{ time.Duration }

// UnmarshalText implements encoding.TextUnmarshaler.
func (d *Duration) UnmarshalText(b []byte) error {
	v, err := time.ParseDuration(string(b))
	if err != nil {
		return err
	}
	d.Duration = v
	return nil
}

// MarshalText implements encoding.TextMarshaler.
func (d Duration) MarshalText() ([]byte, error) { return []byte(d.String()), nil }

// Config is the complete runtime configuration.
type Config struct {
	// Listen is a TCP address ("127.0.0.1:8080") or a Unix socket ("unix:/run/tuplekit/tuplekit.sock").
	Listen string `toml:"listen"`
	// PublicURL is the address users type into the browser, including a sub path if any.
	PublicURL string `toml:"public_url"`
	// DataDir holds the internal SQLite database.
	DataDir string `toml:"data_dir"`
	// TrustedProxies lists IPs or CIDRs whose X-Forwarded-For header is trusted.
	// The keyword "unix" trusts clients connecting through the Unix socket.
	TrustedProxies []string `toml:"trusted_proxies"`
	// LogLevel is one of debug, info, warn, error.
	LogLevel string `toml:"log_level"`

	MasterKey   MasterKeyConfig   `toml:"master_key"`
	Session     SessionConfig     `toml:"session"`
	OIDC        OIDCConfig        `toml:"oidc"`
	Connections ConnectionsConfig `toml:"connections"`
	Audit       AuditConfig       `toml:"audit"`
	Dev         DevConfig         `toml:"dev"`

	// Derived values, filled by Validate.
	publicURL *url.URL
	proxies   []netip.Prefix
	trustUnix bool
}

// MasterKeyConfig says where the key that encrypts stored credentials lives.
// The key can also come from TUPLEKIT_MASTER_KEY or systemd-creds.
type MasterKeyConfig struct {
	File string `toml:"file"`
}

// SessionConfig controls session lifetimes.
type SessionConfig struct {
	IdleTimeout     Duration `toml:"idle_timeout"`
	AbsoluteTimeout Duration `toml:"absolute_timeout"`
	// ReauthWindow is how long a fresh passkey or TOTP confirmation allows dangerous actions.
	ReauthWindow Duration `toml:"reauth_window"`
}

// RoleMapping maps a group of the identity provider to a Tuplekit role.
type RoleMapping struct {
	Group string `toml:"group"`
	Role  string `toml:"role"`
}

// OIDCConfig configures login through an OpenID Connect provider.
type OIDCConfig struct {
	Enabled          bool          `toml:"enabled"`
	Issuer           string        `toml:"issuer"`
	ClientID         string        `toml:"client_id"`
	ClientSecretFile string        `toml:"client_secret_file"`
	DisplayName      string        `toml:"display_name"`
	Scopes           []string      `toml:"scopes"`
	GroupsClaim      string        `toml:"groups_claim"`
	RoleMappings     []RoleMapping `toml:"role_mapping"`
	// ClientSecret is only read from TUPLEKIT_OIDC_CLIENT_SECRET or the secret file.
	ClientSecret string `toml:"-"`
}

// ConnectionsConfig limits which database servers Tuplekit may contact.
type ConnectionsConfig struct {
	// AllowedHosts holds host names, "*.example.com" wildcards, IPs and CIDRs.
	AllowedHosts   []string `toml:"allowed_hosts"`
	ConnectTimeout Duration `toml:"connect_timeout"`
}

// AuditConfig controls the audit log.
type AuditConfig struct {
	// RetentionDays deletes entries older than this many days. 0 keeps everything.
	RetentionDays int `toml:"retention_days"`
	// Forward copies every entry as JSON to "stdout" or "syslog". Empty disables it.
	Forward string `toml:"forward"`
	// MaskValues replaces statement parameters with "***" in the log.
	MaskValues bool `toml:"mask_values"`
}

// DevConfig holds settings for development only.
type DevConfig struct {
	// WebDir serves the frontend from disk instead of the embedded copy.
	WebDir string `toml:"web_dir"`
}

// Default returns the configuration used when no file exists.
func Default() Config {
	return Config{
		Listen:         "127.0.0.1:8080",
		PublicURL:      "http://localhost:8080",
		DataDir:        "/var/lib/tuplekit",
		TrustedProxies: []string{"127.0.0.1/32", "::1/128", "unix"},
		LogLevel:       "info",
		Session: SessionConfig{
			IdleTimeout:     Duration{30 * time.Minute},
			AbsoluteTimeout: Duration{12 * time.Hour},
			ReauthWindow:    Duration{5 * time.Minute},
		},
		OIDC: OIDCConfig{
			DisplayName: "Single sign-on",
			Scopes:      []string{"openid", "profile", "email", "groups"},
			GroupsClaim: "groups",
		},
		Connections: ConnectionsConfig{
			AllowedHosts:   []string{"localhost", "127.0.0.1", "::1"},
			ConnectTimeout: Duration{10 * time.Second},
		},
		Audit: AuditConfig{RetentionDays: 0, MaskValues: true},
	}
}

// Load reads the file at path (if it exists), applies environment variables
// and validates the result. A missing file is not an error when the path is
// the default path.
func Load(path string) (Config, error) {
	cfg := Default()
	if path != "" {
		data, err := os.ReadFile(path) //nolint:gosec // path comes from the operator
		switch {
		case err == nil:
			md, derr := toml.Decode(string(data), &cfg)
			if derr != nil {
				return cfg, fmt.Errorf("config %s: %w", path, derr)
			}
			if undec := md.Undecoded(); len(undec) > 0 {
				return cfg, fmt.Errorf("config %s: unknown keys %v", path, undec)
			}
		case errors.Is(err, os.ErrNotExist) && path == DefaultPath:
		default:
			return cfg, fmt.Errorf("config: %w", err)
		}
	}
	if err := cfg.applyEnv(os.Getenv); err != nil {
		return cfg, err
	}
	if err := cfg.loadSecrets(); err != nil {
		return cfg, err
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	return cfg, nil
}

func splitList(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (c *Config) applyEnv(get func(string) string) error {
	str := map[string]*string{
		"TUPLEKIT_LISTEN":                  &c.Listen,
		"TUPLEKIT_PUBLIC_URL":              &c.PublicURL,
		"TUPLEKIT_DATA_DIR":                &c.DataDir,
		"TUPLEKIT_LOG_LEVEL":               &c.LogLevel,
		"TUPLEKIT_MASTER_KEY_FILE":         &c.MasterKey.File,
		"TUPLEKIT_OIDC_ISSUER":             &c.OIDC.Issuer,
		"TUPLEKIT_OIDC_CLIENT_ID":          &c.OIDC.ClientID,
		"TUPLEKIT_OIDC_CLIENT_SECRET_FILE": &c.OIDC.ClientSecretFile,
		"TUPLEKIT_OIDC_CLIENT_SECRET":      &c.OIDC.ClientSecret,
		"TUPLEKIT_OIDC_DISPLAY_NAME":       &c.OIDC.DisplayName,
		"TUPLEKIT_OIDC_GROUPS_CLAIM":       &c.OIDC.GroupsClaim,
		"TUPLEKIT_AUDIT_FORWARD":           &c.Audit.Forward,
		"TUPLEKIT_DEV_WEB_DIR":             &c.Dev.WebDir,
	}
	for k, p := range str {
		if v := get(k); v != "" {
			*p = v
		}
	}
	lists := map[string]*[]string{
		"TUPLEKIT_TRUSTED_PROXIES": &c.TrustedProxies,
		"TUPLEKIT_ALLOWED_HOSTS":   &c.Connections.AllowedHosts,
		"TUPLEKIT_OIDC_SCOPES":     &c.OIDC.Scopes,
	}
	for k, p := range lists {
		if v := get(k); v != "" {
			*p = splitList(v)
		}
	}
	durs := map[string]*Duration{
		"TUPLEKIT_SESSION_IDLE_TIMEOUT":     &c.Session.IdleTimeout,
		"TUPLEKIT_SESSION_ABSOLUTE_TIMEOUT": &c.Session.AbsoluteTimeout,
		"TUPLEKIT_SESSION_REAUTH_WINDOW":    &c.Session.ReauthWindow,
		"TUPLEKIT_CONNECT_TIMEOUT":          &c.Connections.ConnectTimeout,
	}
	for k, p := range durs {
		if v := get(k); v != "" {
			if err := p.UnmarshalText([]byte(v)); err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
		}
	}
	bools := map[string]*bool{
		"TUPLEKIT_OIDC_ENABLED":      &c.OIDC.Enabled,
		"TUPLEKIT_AUDIT_MASK_VALUES": &c.Audit.MaskValues,
	}
	for k, p := range bools {
		if v := get(k); v != "" {
			b, err := strconv.ParseBool(v)
			if err != nil {
				return fmt.Errorf("%s: %w", k, err)
			}
			*p = b
		}
	}
	if v := get("TUPLEKIT_AUDIT_RETENTION_DAYS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil {
			return fmt.Errorf("TUPLEKIT_AUDIT_RETENTION_DAYS: %w", err)
		}
		c.Audit.RetentionDays = n
	}
	if v := get("TUPLEKIT_OIDC_ROLE_MAPPING"); v != "" {
		c.OIDC.RoleMappings = nil
		for _, pair := range splitList(v) {
			group, role, ok := strings.Cut(pair, "=")
			if !ok {
				return fmt.Errorf("TUPLEKIT_OIDC_ROLE_MAPPING: %q is not group=role", pair)
			}
			c.OIDC.RoleMappings = append(c.OIDC.RoleMappings, RoleMapping{Group: strings.TrimSpace(group), Role: strings.TrimSpace(role)})
		}
	}
	return nil
}

func (c *Config) loadSecrets() error {
	if c.OIDC.ClientSecret == "" && c.OIDC.ClientSecretFile != "" {
		b, err := os.ReadFile(c.OIDC.ClientSecretFile)
		if err != nil {
			return fmt.Errorf("oidc client secret: %w", err)
		}
		c.OIDC.ClientSecret = strings.TrimSpace(string(b))
	}
	return nil
}

// ValidRoles lists the roles the configuration may refer to.
var ValidRoles = []string{"owner", "admin", "developer", "editor", "viewer", "auditor"}

func validRole(r string) bool {
	for _, v := range ValidRoles {
		if v == r {
			return true
		}
	}
	return false
}

func isLoopbackHost(h string) bool {
	if h == "localhost" || strings.HasSuffix(h, ".localhost") {
		return true
	}
	ip, err := netip.ParseAddr(h)
	return err == nil && ip.IsLoopback()
}

// Validate checks the configuration and fills derived values.
func (c *Config) Validate() error {
	var errs []error
	if c.Listen == "" {
		errs = append(errs, errors.New("listen must not be empty"))
	} else if !strings.HasPrefix(c.Listen, "unix:") {
		if _, _, err := net.SplitHostPort(c.Listen); err != nil {
			errs = append(errs, fmt.Errorf("listen: %w", err))
		}
	}
	u, err := url.Parse(c.PublicURL)
	switch {
	case err != nil:
		errs = append(errs, fmt.Errorf("public_url: %w", err))
	case u.Scheme != "https" && u.Scheme != "http":
		errs = append(errs, errors.New("public_url must start with https://"))
	case u.Scheme == "http" && !isLoopbackHost(u.Hostname()):
		errs = append(errs, errors.New("public_url must use https unless the host is localhost"))
	case u.RawQuery != "" || u.Fragment != "":
		errs = append(errs, errors.New("public_url must not contain a query or fragment"))
	default:
		u.Path = strings.TrimSuffix(u.Path, "/")
		c.publicURL = u
	}
	if c.DataDir == "" {
		errs = append(errs, errors.New("data_dir must not be empty"))
	}
	c.proxies = nil
	c.trustUnix = false
	for _, p := range c.TrustedProxies {
		if p == "unix" {
			c.trustUnix = true
			continue
		}
		pre, err := netip.ParsePrefix(p)
		if err != nil {
			ip, ierr := netip.ParseAddr(p)
			if ierr != nil {
				errs = append(errs, fmt.Errorf("trusted_proxies: %q is not an IP or CIDR", p))
				continue
			}
			pre = netip.PrefixFrom(ip, ip.BitLen())
		}
		c.proxies = append(c.proxies, pre.Masked())
	}
	switch c.LogLevel {
	case "debug", "info", "warn", "error":
	default:
		errs = append(errs, fmt.Errorf("log_level %q is not debug, info, warn or error", c.LogLevel))
	}
	if c.Session.IdleTimeout.Duration <= 0 || c.Session.AbsoluteTimeout.Duration <= 0 {
		errs = append(errs, errors.New("session timeouts must be positive"))
	}
	if c.Session.IdleTimeout.Duration > c.Session.AbsoluteTimeout.Duration {
		errs = append(errs, errors.New("session.idle_timeout must not exceed session.absolute_timeout"))
	}
	if c.Session.ReauthWindow.Duration <= 0 {
		errs = append(errs, errors.New("session.reauth_window must be positive"))
	}
	if c.Connections.ConnectTimeout.Duration <= 0 {
		errs = append(errs, errors.New("connections.connect_timeout must be positive"))
	}
	switch c.Audit.Forward {
	case "", "stdout", "syslog":
	default:
		errs = append(errs, fmt.Errorf("audit.forward %q is not stdout or syslog", c.Audit.Forward))
	}
	if c.Audit.RetentionDays < 0 {
		errs = append(errs, errors.New("audit.retention_days must not be negative"))
	}
	if c.OIDC.Enabled {
		if c.OIDC.Issuer == "" || c.OIDC.ClientID == "" {
			errs = append(errs, errors.New("oidc needs issuer and client_id"))
		}
		if c.OIDC.ClientSecret == "" {
			errs = append(errs, errors.New("oidc needs a client secret (client_secret_file or TUPLEKIT_OIDC_CLIENT_SECRET)"))
		}
		for _, m := range c.OIDC.RoleMappings {
			if m.Group == "" || !validRole(m.Role) {
				errs = append(errs, fmt.Errorf("oidc role_mapping: invalid entry %q = %q", m.Group, m.Role))
			}
		}
	}
	return errors.Join(errs...)
}

// PublicURLParsed returns the parsed public URL without a trailing slash.
func (c *Config) PublicURLParsed() *url.URL { return c.publicURL }

// BasePath returns the sub path the app is served under, "" for the root.
func (c *Config) BasePath() string {
	if c.publicURL == nil {
		return ""
	}
	return c.publicURL.Path
}

// Origin returns scheme://host[:port] of the public URL.
func (c *Config) Origin() string {
	if c.publicURL == nil {
		return ""
	}
	return c.publicURL.Scheme + "://" + c.publicURL.Host
}

// IsTrustedProxy reports whether a peer may set forwarding headers.
// An empty address means the peer connected through the Unix socket.
func (c *Config) IsTrustedProxy(addr netip.Addr, unix bool) bool {
	if unix {
		return c.trustUnix
	}
	for _, p := range c.proxies {
		if p.Contains(addr.Unmap()) {
			return true
		}
	}
	return false
}

// ListenIsLocal reports whether the listen address is loopback or a Unix socket.
func (c *Config) ListenIsLocal() bool {
	if strings.HasPrefix(c.Listen, "unix:") {
		return true
	}
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return false
	}
	return isLoopbackHost(host)
}
