// SPDX-License-Identifier: AGPL-3.0-only

package server

import "net/http"

// reactAriaPressableStyle is the hash of the one <style> element React Aria
// injects (touch-action for pressable elements). Allowing exactly this content
// keeps inline styles blocked otherwise. The same rule is in web/src/index.css,
// so nothing breaks if a React Aria update changes the text; the e2e tests then
// report the CSP error.
const reactAriaPressableStyle = "'sha256-38RhXrc7EdReTKsOm23ZPOCUgniTUUcjky8QOOrQx6o='"

// contentSecurityPolicy allows no inline scripts, no other inline styles and no framing.
const contentSecurityPolicy = "default-src 'none'; script-src 'self'; style-src 'self' " + reactAriaPressableStyle + "; img-src 'self' data:; " +
	"font-src 'self'; connect-src 'self'; manifest-src 'self'; form-action 'self'; " +
	"frame-ancestors 'none'; base-uri 'self'"

// securityHeaders sets the hardening headers on every response.
func securityHeaders(https bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", contentSecurityPolicy)
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cross-Origin-Opener-Policy", "same-origin")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=(), payment=(), usb=()")
		if https {
			h.Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
		}
		next.ServeHTTP(w, r)
	})
}
