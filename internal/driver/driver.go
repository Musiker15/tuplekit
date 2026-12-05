// SPDX-License-Identifier: AGPL-3.0-only

// Package driver defines the interface every database engine implements and
// the registry of available engines.
package driver

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"sort"
	"time"
)

// Engine names a database system.
type Engine string

// Supported engines.
const (
	Postgres Engine = "postgres"
	MariaDB  Engine = "mariadb"
)

// TLSMode controls encryption of the connection to the database server.
type TLSMode string

// TLS modes. VerifyFull is the default for new connections.
const (
	TLSVerifyFull TLSMode = "verify-full" // encrypt and check certificate and host name
	TLSRequire    TLSMode = "require"     // encrypt without checking the certificate
	TLSDisable    TLSMode = "disable"     // no encryption, for local servers only
)

// Valid reports whether m is a known mode.
func (m TLSMode) Valid() bool { return m == TLSVerifyFull || m == TLSRequire || m == TLSDisable }

// DialFunc opens the network connection; the allow list is enforced here.
type DialFunc func(ctx context.Context, network, addr string) (net.Conn, error)

// Params describe how to reach a database server.
type Params struct {
	Host     string
	Port     int
	Database string
	Username string
	Password string
	TLS      TLSMode
	// CACert is an optional PEM bundle for TLSVerifyFull.
	CACert  string
	Timeout time.Duration
	Dial    DialFunc
}

// TLSConfig builds the client TLS configuration for p, or nil for TLSDisable.
func (p Params) TLSConfig() (*tls.Config, error) {
	switch p.TLS {
	case TLSDisable:
		return nil, nil
	case TLSRequire:
		return &tls.Config{ServerName: p.Host, MinVersion: tls.VersionTLS12, InsecureSkipVerify: true}, nil //nolint:gosec // the operator chose "require" explicitly
	case TLSVerifyFull, "":
		cfg := &tls.Config{ServerName: p.Host, MinVersion: tls.VersionTLS12}
		if p.CACert != "" {
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM([]byte(p.CACert)) {
				return nil, errors.New("CA certificate is not valid PEM")
			}
			cfg.RootCAs = pool
		}
		return cfg, nil
	}
	return nil, fmt.Errorf("unknown TLS mode %q", p.TLS)
}

// ServerInfo describes a connected server.
type ServerInfo struct {
	Engine  Engine `json:"engine"`
	Version string `json:"version"`
	Major   int    `json:"major"`
	Minor   int    `json:"minor"`
	// Supported is false for versions older than Tuplekit supports.
	Supported    bool     `json:"supported"`
	User         string   `json:"user"`
	Database     string   `json:"database"`
	TLS          bool     `json:"tls"`
	Capabilities []string `json:"capabilities"`
}

// Conn is an open connection to a database server.
type Conn interface {
	ServerInfo(ctx context.Context) (ServerInfo, error)
	Close() error
}

// Driver is implemented by every engine.
type Driver interface {
	Engine() Engine
	DefaultPort() int
	// QuoteIdentifier returns name as a quoted identifier, or an error if the
	// engine cannot represent it.
	QuoteIdentifier(name string) (string, error)
	Connect(ctx context.Context, p Params) (Conn, error)
}

var registry = map[Engine]Driver{}

// Register makes a driver available. It is called from init functions.
func Register(d Driver) { registry[d.Engine()] = d }

// Get returns the driver for an engine.
func Get(e Engine) (Driver, bool) {
	d, ok := registry[e]
	return d, ok
}

// Engines lists the registered engines.
func Engines() []Engine {
	out := make([]Engine, 0, len(registry))
	for e := range registry {
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// ErrUnsupportedServer is returned for MySQL or versions that are too old.
var ErrUnsupportedServer = errors.New("unsupported database server")
