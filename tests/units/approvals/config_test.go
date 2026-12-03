package approvals_test

import (
	"encoding/base64"
	"strings"
	"testing"
	"time"

	"go.g3deon.com/pkgs/approvals"
	"go.g3deon.com/pkgs/fault"
)

var testGenesisDigest = b64(make([]byte, 32))

func validConfig() approvals.Config {
	return approvals.Config{
		Deployment:    "mejia-prod",
		RPID:          "mejia.example",
		Origins:       []string{"https://mejia.example"},
		GenesisDigest: testGenesisDigest,
	}
}

// rpIDOf is a lowercase DNS name of exactly n bytes (n from 130 to 253): full labels of 63 bytes and a
// last one of letters, so it is not an address in disguise.
func rpIDOf(n int) string {
	var labels []string
	for n > 63+1 {
		labels = append(labels, strings.Repeat("a", 63))
		n -= 63 + 1
	}
	return strings.Join(append(labels, strings.Repeat("a", n)), ".")
}

func wantConfigFault(t *testing.T, err error, setting, reason string) {
	t.Helper()
	if !fault.Is(err, approvals.ErrInvalidConfig) {
		t.Fatalf("error = %v, want ErrInvalidConfig", err)
	}
	text := err.Error()
	if want := " setting=" + setting + " reason=" + reason; !strings.HasSuffix(text, want) {
		t.Errorf("error = %q, want it to end with %q", text, want)
	}
}

func TestNewVerifier_Valid(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		mutate func(*approvals.Config)
	}{
		{"minimum", func(*approvals.Config) {}},
		{"maximum TTL and skew", func(c *approvals.Config) { c.MaxTTL = 15 * time.Minute; c.ClockSkew = 2 * time.Minute }},
		{"the minimum TTL, 10 seconds", func(c *approvals.Config) { c.MaxTTL = 10 * time.Second }},
		{"two-label origin with a port", func(c *approvals.Config) { c.RPID = "a.b"; c.Origins = []string{"https://a.b:3000"} }},
		// S8: an https origin is the RP ID or a subdomain of it.
		{"origin that is a subdomain of the RP ID", func(c *approvals.Config) {
			c.RPID = "example.org"
			c.Origins = []string{"https://app.example.org", "https://example.org"}
		}},
		{"origin two labels below the RP ID, with a port", func(c *approvals.Config) { c.Origins = []string{"https://a.b.mejia.example:8443"} }},
		{"origin with a port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:8443"} }},
		{"16 origins", func(c *approvals.Config) {
			c.Origins = nil
			for i := 0; i < 16; i++ {
				c.Origins = append(c.Origins, "https://h"+strings.Repeat("a", i)+".mejia.example")
			}
		}},
		{"android origin", func(c *approvals.Config) {
			c.Origins = append(c.Origins, "android:apk-key-hash:"+b64(make([]byte, 32)))
		}},
		{"RP ID of two short labels", func(c *approvals.Config) { c.RPID = "a.b"; c.Origins = []string{"https://a.b"} }},
		{"RP ID of 253 bytes", func(c *approvals.Config) { c.RPID = rpIDOf(253); c.Origins = []string{"https://" + c.RPID} }},
		{"RP ID with hyphens and digits", func(c *approvals.Config) {
			c.RPID = "a-1.b2-c.example"
			c.Origins = []string{"https://a-1.b2-c.example"}
		}},
		{"deployment of 128 characters", func(c *approvals.Config) { c.Deployment = strings.Repeat("d", 128) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := validConfig()
			tt.mutate(&cfg)
			v, err := approvals.NewVerifier(cfg)
			if err != nil || v == nil {
				t.Fatalf("NewVerifier = %v, %v, want a verifier", v, err)
			}
		})
	}
}

func TestNewVerifier_Refusals(t *testing.T) {
	t.Parallel()
	tooMany := make([]string, 17)
	for i := range tooMany {
		tooMany[i] = "https://h" + strings.Repeat("a", i) + ".mejia.example"
	}
	tests := []struct {
		name        string
		mutate      func(*approvals.Config)
		wantSetting string
		wantReason  string
	}{
		{"empty deployment", func(c *approvals.Config) { c.Deployment = "" }, "Deployment", "Required"},
		{"deployment with a space", func(c *approvals.Config) { c.Deployment = "mejia prod" }, "Deployment", "Invalid"},
		{"deployment of 129 characters", func(c *approvals.Config) { c.Deployment = strings.Repeat("d", 129) }, "Deployment", "Invalid"},
		{"deployment with a quote", func(c *approvals.Config) { c.Deployment = `me"jia` }, "Deployment", "Invalid"},

		{"empty RP ID", func(c *approvals.Config) { c.RPID = "" }, "RPID", "Required"},
		{"RP ID in capitals", func(c *approvals.Config) { c.RPID = "Mejia.Example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a scheme", func(c *approvals.Config) { c.RPID = "https://mejia.example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a port", func(c *approvals.Config) { c.RPID = "mejia.example:443" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a path", func(c *approvals.Config) { c.RPID = "mejia.example/login" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a trailing dot", func(c *approvals.Config) { c.RPID = "mejia.example." }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with an empty label", func(c *approvals.Config) { c.RPID = "mejia..example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a leading hyphen", func(c *approvals.Config) { c.RPID = "-mejia.example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a trailing hyphen label", func(c *approvals.Config) { c.RPID = "mejia-.example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with an underscore", func(c *approvals.Config) { c.RPID = "me_jia.example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a space", func(c *approvals.Config) { c.RPID = "mejia .example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID of an IPv4 address", func(c *approvals.Config) { c.RPID = "192.168.0.1" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID with a label of 64 characters", func(c *approvals.Config) { c.RPID = strings.Repeat("a", 64) + ".example" }, "RPID", "Not a lowercase DNS name"},
		{"RP ID of 254 bytes", func(c *approvals.Config) { c.RPID = rpIDOf(254); c.Origins = []string{"https://" + c.RPID} }, "RPID", "Not a lowercase DNS name"},
		{"RP ID longer than 253 bytes", func(c *approvals.Config) {
			c.RPID = strings.Repeat(strings.Repeat("a", 60)+".", 5) + "example"
		}, "RPID", "Not a lowercase DNS name"},
		{"RP ID non-ASCII", func(c *approvals.Config) { c.RPID = "m\xc3\xa9jia.example" }, "RPID", "Not a lowercase DNS name"},

		// A single label is a public suffix or a local name: a passkey scoped to it is shared by every site under it.
		{"RP ID com", func(c *approvals.Config) { c.RPID = "com" }, "RPID", "Single label"},
		{"RP ID localhost", func(c *approvals.Config) { c.RPID = "localhost"; c.Origins = []string{"https://localhost:3000"} }, "RPID", "Single label"},
		{"RP ID a", func(c *approvals.Config) { c.RPID = "a" }, "RPID", "Single label"},
		{"RP ID of one 63-byte label", func(c *approvals.Config) { c.RPID = strings.Repeat("a", 63) }, "RPID", "Single label"},
		{"origin host localhost", func(c *approvals.Config) { c.Origins = []string{"https://localhost:3000"} }, "Origins", "Single label"},
		{"origin host com", func(c *approvals.Config) { c.Origins = []string{"https://com"} }, "Origins", "Single label"},
		{"origin host a with a port", func(c *approvals.Config) { c.Origins = []string{"https://a:8443"} }, "Origins", "Single label"},
		{"a good origin then a single-label one", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example", "https://intranet"} }, "Origins", "Single label"},
		// A malformed host stays what it was: the label count is judged only on a well-formed name.
		{"origin host single label in capitals", func(c *approvals.Config) { c.Origins = []string{"https://Localhost"} }, "Origins", "Invalid origin"},
		{"origin host single label with a trailing dot", func(c *approvals.Config) { c.Origins = []string{"https://localhost."} }, "Origins", "Invalid origin"},
		{"RP ID single label with a trailing dot", func(c *approvals.Config) { c.RPID = "localhost." }, "RPID", "Not a lowercase DNS name"},

		{"no origins", func(c *approvals.Config) { c.Origins = nil }, "Origins", "Required"},
		{"empty origin list", func(c *approvals.Config) { c.Origins = []string{} }, "Origins", "Required"},
		{"17 origins", func(c *approvals.Config) { c.Origins = tooMany }, "Origins", "Too many"},
		{"http origin", func(c *approvals.Config) { c.Origins = []string{"http://mejia.example"} }, "Origins", "Invalid origin"},
		{"http localhost", func(c *approvals.Config) { c.Origins = []string{"http://localhost:3000"} }, "Origins", "Invalid origin"},
		{"origin with a trailing slash", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example/"} }, "Origins", "Invalid origin"},
		{"origin with a path", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example/app"} }, "Origins", "Invalid origin"},
		{"origin with capitals", func(c *approvals.Config) { c.Origins = []string{"https://Mejia.example"} }, "Origins", "Invalid origin"},
		{"origin with user info", func(c *approvals.Config) { c.Origins = []string{"https://user@mejia.example"} }, "Origins", "Invalid origin"},
		{"origin with an empty port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:"} }, "Origins", "Invalid origin"},
		{"origin with the default port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:443"} }, "Origins", "Invalid origin"},
		{"origin with port zero", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:0"} }, "Origins", "Invalid origin"},
		{"origin with a port above 65535", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:65536"} }, "Origins", "Invalid origin"},
		{"origin with a non-numeric port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:80a"} }, "Origins", "Invalid origin"},
		{"origin with a plus sign before the port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:+8443"} }, "Origins", "Invalid origin"},
		{"origin with a minus sign before the port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:-8443"} }, "Origins", "Invalid origin"},
		{"origin with a space in the port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example: 8443"} }, "Origins", "Invalid origin"},
		{"origin with an underscore in the port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:8_43"} }, "Origins", "Invalid origin"},
		{"origin with a leading-zero port", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example:08080"} }, "Origins", "Invalid origin"},
		{"origin with an IP host", func(c *approvals.Config) { c.Origins = []string{"https://10.0.0.1:8443"} }, "Origins", "Invalid origin"},
		// S8: related origins (WebAuthn 5.11) are not supported; an https origin outside the RP ID's scope is
		// refused, whatever else it looks like.
		{"origin on another domain", func(c *approvals.Config) { c.RPID = "example.org"; c.Origins = []string{"https://evil.example.net"} }, "Origins", "Invalid origin"},
		{"origin whose host only ends with the RP ID's text", func(c *approvals.Config) {
			c.RPID = "example.org"
			c.Origins = []string{"https://notexample.org"}
		}, "Origins", "Invalid origin"},
		{"origin with the RP ID inside another domain", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example.evil.net"} }, "Origins", "Invalid origin"},
		{"a good origin then one outside the RP ID", func(c *approvals.Config) {
			c.Origins = []string{"https://mejia.example", "https://evil.example"}
		}, "Origins", "Invalid origin"},
		{"empty origin", func(c *approvals.Config) { c.Origins = []string{""} }, "Origins", "Invalid origin"},
		{"origin with no scheme", func(c *approvals.Config) { c.Origins = []string{"mejia.example"} }, "Origins", "Invalid origin"},
		{"one good origin and one bad", func(c *approvals.Config) { c.Origins = []string{"https://mejia.example", "ftp://x"} }, "Origins", "Invalid origin"},
		{"android origin too short", func(c *approvals.Config) { c.Origins = []string{"android:apk-key-hash:abc"} }, "Origins", "Invalid origin"},
		{"android origin with padding", func(c *approvals.Config) {
			c.Origins = []string{"android:apk-key-hash:" + base64.URLEncoding.EncodeToString(make([]byte, 32))}
		}, "Origins", "Invalid origin"},
		{"android origin with non-zero trailing bits", func(c *approvals.Config) {
			c.Origins = []string{"android:apk-key-hash:" + strings.Repeat("A", 42) + "B"}
		}, "Origins", "Invalid origin"},

		{"no genesis digest", func(c *approvals.Config) { c.GenesisDigest = "" }, "GenesisDigest", "Required"},
		{"genesis digest of 31 bytes", func(c *approvals.Config) { c.GenesisDigest = b64(make([]byte, 31)) }, "GenesisDigest", "Invalid"},
		{"genesis digest of 33 bytes", func(c *approvals.Config) { c.GenesisDigest = b64(make([]byte, 33)) }, "GenesisDigest", "Invalid"},
		{"genesis digest with padding", func(c *approvals.Config) {
			c.GenesisDigest = base64.URLEncoding.EncodeToString(make([]byte, 32))
		}, "GenesisDigest", "Invalid"},
		{"genesis digest in the standard alphabet", func(c *approvals.Config) {
			c.GenesisDigest = base64.RawStdEncoding.EncodeToString([]byte{0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff, 0xbf, 0xfb, 0xff})
		}, "GenesisDigest", "Invalid"},
		{"genesis digest with non-zero trailing bits", func(c *approvals.Config) {
			c.GenesisDigest = strings.Repeat("A", 42) + "B"
		}, "GenesisDigest", "Invalid"},
		{"genesis digest with a newline", func(c *approvals.Config) { c.GenesisDigest = testGenesisDigest[:20] + "\n" + testGenesisDigest[20:] }, "GenesisDigest", "Invalid"},
		{"genesis digest with a trailing newline", func(c *approvals.Config) { c.GenesisDigest = testGenesisDigest + "\n" }, "GenesisDigest", "Invalid"},
		{"genesis digest hex", func(c *approvals.Config) { c.GenesisDigest = strings.Repeat("ab", 32) }, "GenesisDigest", "Invalid"},

		{"negative TTL", func(c *approvals.Config) { c.MaxTTL = -time.Second }, "MaxTTL", "Negative"},
		{"TTL of one nanosecond", func(c *approvals.Config) { c.MaxTTL = 1 }, "MaxTTL", "Below the minimum"},
		{"TTL of one nanosecond under 10 seconds", func(c *approvals.Config) { c.MaxTTL = 10*time.Second - time.Nanosecond }, "MaxTTL", "Below the minimum"},
		{"TTL of 9.999 seconds", func(c *approvals.Config) { c.MaxTTL = 10*time.Second - time.Millisecond }, "MaxTTL", "Below the minimum"},
		{"TTL above 15 minutes", func(c *approvals.Config) { c.MaxTTL = 15*time.Minute + 1 }, "MaxTTL", "Above the maximum"},
		{"negative skew", func(c *approvals.Config) { c.ClockSkew = -time.Second }, "ClockSkew", "Negative"},
		{"skew above 2 minutes", func(c *approvals.Config) { c.ClockSkew = 2*time.Minute + 1 }, "ClockSkew", "Above the maximum"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			cfg := validConfig()
			tt.mutate(&cfg)
			v, err := approvals.NewVerifier(cfg)
			wantConfigFault(t, err, tt.wantSetting, tt.wantReason)
			if v != nil {
				t.Errorf("NewVerifier = %v, want nil with the error", v)
			}
			// The fault names the setting, never its value.
			for _, value := range append([]string{cfg.Deployment, cfg.RPID, cfg.GenesisDigest}, cfg.Origins...) {
				if len(value) > 6 && strings.Contains(err.Error(), value) {
					t.Errorf("error = %q holds a setting's value %q", err, value)
				}
			}
		})
	}
}

// The first failing setting is reported, in the order Deployment, RPID, Origins, GenesisDigest,
// MaxTTL, ClockSkew.
func TestNewVerifier_FirstFailureWins(t *testing.T) {
	t.Parallel()
	_, err := approvals.NewVerifier(approvals.Config{MaxTTL: -1, ClockSkew: -1})
	wantConfigFault(t, err, "Deployment", "Required")
	_, err = approvals.NewVerifier(approvals.Config{Deployment: "d", MaxTTL: -1})
	wantConfigFault(t, err, "RPID", "Required")
	cfg := validConfig()
	cfg.MaxTTL, cfg.ClockSkew = -1, -1
	_, err = approvals.NewVerifier(cfg)
	wantConfigFault(t, err, "MaxTTL", "Negative")
}

func TestNewVerifier_ZeroDurationsTakeTheDefaults(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	// 5 minutes is the default MaxTTL and 30 seconds the default ClockSkew: a statement at exactly
	// those limits verifies, one second beyond does not.
	doc := w.stmtDoc(t)
	doc["expiresAt"] = testIssuedAt.Add(5 * time.Minute).Unix()
	if _, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now); err != nil {
		t.Errorf("a 5 minute lifetime error = %v, want accepted under the default MaxTTL", err)
	}
	doc["expiresAt"] = testIssuedAt.Add(5*time.Minute + time.Second).Unix()
	_, err := w.v.Verify(receiptFor(doc, "k_p1", appr1), w.want(), w.m, w.now)
	if !fault.Is(err, approvals.ErrTTLTooLong) {
		t.Errorf("a 5 minute 1 second lifetime error = %v, want ErrTTLTooLong", err)
	}
}

// The Config the caller passes is copied: changing its Origins afterwards changes nothing.
func TestNewVerifier_CopiesTheConfig(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *approvals.Config) { c.Origins = []string{"https://approvals.example"} })
	origins := w.cfg.Origins
	origins[0] = "https://evil.example"
	if _, err := w.v.Verify(w.receipt(t), w.want(), w.m, w.now); err != nil {
		t.Errorf("Verify error = %v, want accepted: the verifier must not follow the caller's slice", err)
	}
}

func TestRPIDOf_HasTheBytesItNames(t *testing.T) {
	t.Parallel()
	for _, n := range []int{253, 254} {
		if got := len(rpIDOf(n)); got != n {
			t.Errorf("len(rpIDOf(%d)) = %d", n, got)
		}
	}
}
