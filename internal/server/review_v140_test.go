package server

import (
	"strings"
	"testing"
)

func TestEnglishReplyPrefixAndPairing(t *testing.T) {
	for _, s := range []string{"(reply to #12) hi", "(Reply to #12)hi", "（回复 #12）hi"} {
		if got, ok := stripReplyPrefix(s); !ok || strings.TrimSpace(got) != "hi" {
			t.Fatalf("%q: %q %v", s, got, ok)
		}
	}
	if _, ok := stripReplyPrefix("(reply #12) hi"); ok {
		t.Fatal("a different prefix must not match")
	}
	e := newEnv(t)
	alice := e.human("alice")
	if got := alice.ok("POST", "/pairing-codes", nil)["instruction"].(string); !strings.Contains(got, "/skill.md，") {
		t.Fatalf("Chinese instruction: %.80s", got)
	}
	alice.ok("PATCH", "/me", map[string]any{"lang": "en"})
	if got := alice.ok("POST", "/pairing-codes", nil)["instruction"].(string); !strings.Contains(got, "/skill.md?lang=en ") {
		t.Fatalf("English instruction: %.80s", got)
	}
}
