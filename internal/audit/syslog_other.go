// SPDX-License-Identifier: AGPL-3.0-only

//go:build windows || plan9

package audit

import "errors"

// SyslogForwarder is not available on this platform.
type SyslogForwarder struct{}

// NewSyslogForwarder always fails on this platform.
func NewSyslogForwarder() (*SyslogForwarder, error) {
	return nil, errors.New("syslog is not supported on this platform")
}

// Forward implements Forwarder.
func (s *SyslogForwarder) Forward([]byte) error { return nil }
