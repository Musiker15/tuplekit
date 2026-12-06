// SPDX-License-Identifier: AGPL-3.0-only

//go:build !windows && !plan9

package audit

import "log/syslog"

// SyslogForwarder sends entries to the local syslog daemon.
type SyslogForwarder struct{ w *syslog.Writer }

// NewSyslogForwarder connects to the local syslog with the tag "tuplekit-audit".
func NewSyslogForwarder() (*SyslogForwarder, error) {
	w, err := syslog.New(syslog.LOG_INFO|syslog.LOG_AUTHPRIV, "tuplekit-audit")
	if err != nil {
		return nil, err
	}
	return &SyslogForwarder{w: w}, nil
}

// Forward implements Forwarder.
func (s *SyslogForwarder) Forward(line []byte) error { return s.w.Info(string(line)) }
