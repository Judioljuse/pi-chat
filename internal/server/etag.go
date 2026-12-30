package server

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
)

func etagMatches(header, tag string) bool {
	if header == "" {
		return false
	}
	norm := strings.TrimPrefix(tag, "W/")
	for _, part := range strings.Split(header, ",") {
		p := strings.TrimSpace(part)
		if p == "*" || p == tag || strings.TrimPrefix(p, "W/") == norm {
			return true
		}
	}
	return false
}

func weakETag(b []byte) string {
	sum := sha256.Sum256(b)
	return `W/"` + hex.EncodeToString(sum[:8]) + `"`
}

// etagJSON marshals v, computes a weak SHA-256 ETag, and replies 304 when If-None-Match matches.
func etagJSON(c *ctx, v any) (any, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	tag := weakETag(b)
	h := c.w.Header()
	h.Set("ETag", tag)
	// These are viewer-specific snapshots, including private task readings.
	// Revalidate every use and keep them out of shared caches.
	h.Set("Cache-Control", "private, no-cache")
	h.Add("Vary", "Cookie, Authorization, X-Pichat-Lang")
	if etagMatches(c.r.Header.Get("If-None-Match"), tag) {
		c.w.WriteHeader(http.StatusNotModified)
		return nil, nil
	}
	h.Set("Content-Type", "application/json; charset=utf-8")
	c.w.WriteHeader(http.StatusOK)
	c.w.Write(b)
	return nil, nil
}
