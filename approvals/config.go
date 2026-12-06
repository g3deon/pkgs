package approvals

import (
	"strconv"
	"strings"
	"time"

	"go.g3deon.com/pkgs/fault"
)

const (
	defaultMaxTTL    = 5 * time.Minute
	defaultClockSkew = 30 * time.Second
	minMaxTTL        = 10 * time.Second
	maxMaxTTL        = 15 * time.Minute
	maxClockSkew     = 2 * time.Minute
	maxOrigins       = 16

	defaultMaxManifestAge = 720 * time.Hour  // 30 days
	minMaxManifestAge     = 24 * time.Hour   // 1 day
	maxMaxManifestAge     = 2160 * time.Hour // 90 days

	androidOriginPrefix = "android:apk-key-hash:"
	androidHashChars    = 43 // 32 bytes in unpadded base64url
)

// The "reason" values of ErrInvalidConfig, a closed list. The pair "setting" names the field of
// Config; neither ever holds the value.
const (
	reasonRequired  = "Required"
	reasonInvalid   = "Invalid"
	reasonNotDNS    = "Not a lowercase DNS name"
	reasonTooMany   = "Too many"
	reasonBadOrigin = "Invalid origin"
	reasonNegative  = "Negative"
	reasonAboveMax  = "Above the maximum"
	reasonSingleLbl = "Single label"
	reasonBelowMin  = "Below the minimum"
)

// Config is the verifier's section of a program's configuration; config fills it. MaxTTL, ClockSkew
// and MaxManifestAge left at zero take the defaults in their tags, whether the struct was built by
// hand or the environment gave 0: NewVerifier cannot tell the two apart.
type Config struct {
	// Deployment is this installation's ID, in every statement and manifest.
	Deployment string `env:"APPROVALS_DEPLOYMENT" yaml:"deployment"`
	// RPID is the WebAuthn relying party ID: a lowercase DNS name of at least two labels, per
	// deployment (mejia.example for a self-hosted client, g3deon.app for G3deon's), never a constant.
	RPID string `env:"APPROVALS_RP_ID" yaml:"rpId"`
	// Origins are the exact origins the passkey ceremony may run on: https://host[:port] with a host
	// that is RPID or a subdomain of it (at least two labels), or an android:apk-key-hash: origin
	// (WebAuthn 13.4.9 allows OS-specific origins). Related origins (WebAuthn 5.11) are not supported.
	Origins []string `env:"APPROVALS_ORIGINS" yaml:"origins"`
	// GenesisDigest pins version 1 of the manifest: the base64url body digest (Manifest.Digest of the
	// genesis), set out of band when Host is installed, never by Atta.
	GenesisDigest string `env:"APPROVALS_GENESIS_DIGEST" yaml:"genesisDigest"`
	// MaxTTL is the longest lifetime (ExpiresAt - IssuedAt) a statement may have: 10 seconds to 15
	// minutes.
	MaxTTL time.Duration `env:"APPROVALS_MAX_TTL" yaml:"maxTTL" default:"5m"`
	// ClockSkew is how far a statement's IssuedAt may be ahead of the verifier's clock.
	ClockSkew time.Duration `env:"APPROVALS_CLOCK_SKEW" yaml:"clockSkew" default:"30s"`
	// MaxManifestAge is how long a manifest is trusted after its issuedAt: once the manifest passed to
	// Verify as trust is older, Verify refuses every receipt (ErrManifestStale, reason "Too old"), so
	// a Host that stops receiving manifests stops approving instead of trusting its last one for ever.
	// From 1 day to 90 days; 0 takes 30 days. The administrators publish a successor (one that changes
	// nothing but its version, previous and issuedAt, if nothing else is to change) before it runs
	// out. A manifest dated more than ClockSkew ahead of the verifier's clock is refused too ("Issued
	// in the future"). Only the head's age is judged, and only by Verify and Verifier.CheckFresh:
	// OpenGenesis, Next, Review and ReviewGenesis take no clock, so a Host replays a chain of any age.
	MaxManifestAge time.Duration `env:"APPROVALS_MAX_MANIFEST_AGE" yaml:"maxManifestAge" default:"720h"`
}

// Verifier checks approvals and manifests under one Config, which never changes. Only NewVerifier
// makes one. Safe for concurrent use: it holds no state beyond its settings.
type Verifier struct {
	deployment string
	rpID       string
	origins    []string
	genesis    [32]byte
	maxTTL     time.Duration
	clockSkew  time.Duration
	// maxManifestAge is how old the trust head may be.
	maxManifestAge time.Duration
}

// NewVerifier fills MaxTTL, ClockSkew and MaxManifestAge when zero, then refuses a setting out of
// range with ErrInvalidConfig, whose pairs name the setting and a reason from a closed list
// ("Required", "Invalid", "Not a lowercase DNS name", "Single label", "Too many", "Invalid origin",
// "Negative", "Below the minimum", "Above the maximum") and never the value. An RP ID, or the host
// of an https origin, that is a well-formed name of one label ("com", "localhost") is "Single
// label": it is a public suffix or a local name, and a passkey scoped to it would be shared by
// every site under it. An https origin whose host is neither the RP ID nor a subdomain of it is
// "Invalid origin". A MaxTTL under 10 seconds is "Below the minimum" (0 takes the default). A
// MaxManifestAge below 24 hours is "Below the minimum" (a refresh needs a threshold of
// administrators to review and sign, not an hourly job, and a typo such as 30m meant as 30 days
// would stop every approval at once), above 90 days "Above the maximum" (the setting is also the
// window in which a withheld revocation or a rolled-back head is still accepted), negative
// "Negative"; there is no way to switch the check off.
func NewVerifier(cfg Config) (*Verifier, error) {
	if cfg.MaxManifestAge == 0 {
		cfg.MaxManifestAge = defaultMaxManifestAge
	}
	if cfg.MaxTTL == 0 {
		cfg.MaxTTL = defaultMaxTTL
	}
	if cfg.ClockSkew == 0 {
		cfg.ClockSkew = defaultClockSkew
	}
	switch {
	case cfg.Deployment == "":
		return nil, invalidConfig("Deployment", reasonRequired)
	case !validText(cfg.Deployment):
		return nil, invalidConfig("Deployment", reasonInvalid)
	case cfg.RPID == "":
		return nil, invalidConfig("RPID", reasonRequired)
	case !validRPID(cfg.RPID):
		return nil, invalidConfig("RPID", reasonNotDNS)
	case isSingleLabel(cfg.RPID):
		return nil, invalidConfig("RPID", reasonSingleLbl)
	case len(cfg.Origins) == 0:
		return nil, invalidConfig("Origins", reasonRequired)
	case len(cfg.Origins) > maxOrigins:
		return nil, invalidConfig("Origins", reasonTooMany)
	}
	for _, o := range cfg.Origins {
		if reason := originReason(o, cfg.RPID); reason != "" {
			return nil, invalidConfig("Origins", reason)
		}
	}
	if cfg.GenesisDigest == "" {
		return nil, invalidConfig("GenesisDigest", reasonRequired)
	}
	digest, ok := decodeB64(cfg.GenesisDigest)
	if !ok || len(digest) != 32 {
		return nil, invalidConfig("GenesisDigest", reasonInvalid)
	}
	switch {
	case cfg.MaxTTL < 0:
		return nil, invalidConfig("MaxTTL", reasonNegative)
	case cfg.MaxTTL < minMaxTTL:
		// Below ten seconds no person can read a statement and touch a passkey in time.
		return nil, invalidConfig("MaxTTL", reasonBelowMin)
	case cfg.MaxTTL > maxMaxTTL:
		return nil, invalidConfig("MaxTTL", reasonAboveMax)
	case cfg.ClockSkew < 0:
		return nil, invalidConfig("ClockSkew", reasonNegative)
	case cfg.ClockSkew > maxClockSkew:
		return nil, invalidConfig("ClockSkew", reasonAboveMax)
	case cfg.MaxManifestAge < 0:
		return nil, invalidConfig("MaxManifestAge", reasonNegative)
	case cfg.MaxManifestAge < minMaxManifestAge:
		return nil, invalidConfig("MaxManifestAge", reasonBelowMin)
	case cfg.MaxManifestAge > maxMaxManifestAge:
		return nil, invalidConfig("MaxManifestAge", reasonAboveMax)
	}
	v := &Verifier{
		deployment: cfg.Deployment,
		rpID:       cfg.RPID,
		origins:    append([]string(nil), cfg.Origins...),
		maxTTL:     cfg.MaxTTL,
		clockSkew:  cfg.ClockSkew,

		maxManifestAge: cfg.MaxManifestAge,
	}
	copy(v.genesis[:], digest)
	return v, nil
}

func invalidConfig(setting, reason string) error {
	return fault.New(ErrInvalidConfig, "setting", setting, "reason", reason)
}

// validRPID is a lowercase DNS name: labels of lowercase letters, digits and hyphens, 1 to 63
// bytes, not starting or ending with a hyphen, at most 253 bytes in all, no scheme, port, path or
// trailing dot. A name whose last label is all digits is an IP address in disguise, which is not an
// RP ID.
func validRPID(s string) bool {
	if len(s) == 0 || len(s) > 253 {
		return false
	}
	labels := strings.Split(s, ".")
	for _, l := range labels {
		if len(l) < 1 || len(l) > 63 || l[0] == '-' || l[len(l)-1] == '-' {
			return false
		}
		for i := 0; i < len(l); i++ {
			if c := l[i]; !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	last := labels[len(labels)-1]
	for i := 0; i < len(last); i++ {
		if last[i] < '0' || last[i] > '9' {
			return true
		}
	}
	return false
}

// originReason is "" for an origin that is acceptable, "Single label" for an https origin whose
// host is a well-formed name of one label, and "Invalid origin" for anything else. An origin is
// https://<host>[:port] with a lowercase host of at least two labels, no path, no trailing slash,
// no user info and no explicit default port (a browser never writes :443, so such an origin would
// never match), or android:apk-key-hash:<43 canonical base64url characters>.
//
// An https host must also be rpID or end in "." + rpID, else "Invalid origin": a passkey is scoped
// to its RP ID, so an origin outside it could not complete an honest ceremony, and listing one only
// widens who may run it (related origins, WebAuthn 5.11, are not supported in v1). Android origins
// have no host and are exempt. The label count is judged first, so "https://localhost" stays a
// single label.
func originReason(o, rpID string) string {
	if rest, ok := strings.CutPrefix(o, androidOriginPrefix); ok {
		if len(rest) != androidHashChars {
			return reasonBadOrigin
		}
		if b, ok := decodeB64(rest); !ok || len(b) != 32 {
			return reasonBadOrigin
		}
		return ""
	}
	rest, ok := strings.CutPrefix(o, "https://")
	if !ok {
		return reasonBadOrigin
	}
	host, port, hasPort := strings.Cut(rest, ":")
	if !validRPID(host) {
		return reasonBadOrigin
	}
	// The port is judged before the label count, so a malformed origin is never named a single label.
	if hasPort && !validPort(port) {
		return reasonBadOrigin
	}
	if isSingleLabel(host) {
		return reasonSingleLbl
	}
	if host != rpID && !strings.HasSuffix(host, "."+rpID) {
		return reasonBadOrigin
	}
	return ""
}

func validPort(port string) bool {
	if port == "" || port[0] == '0' || len(port) > 5 {
		return false
	}
	// ASCII digits only: Atoi alone accepts a sign and an underscore-free "+8443".
	for i := 0; i < len(port); i++ {
		if port[i] < '0' || port[i] > '9' {
			return false
		}
	}
	n, err := strconv.Atoi(port)
	return err == nil && n >= 1 && n <= 65535 && n != 443
}

// isSingleLabel reports whether a name that validRPID accepts has one label.
func isSingleLabel(name string) bool { return validRPID(name) && !strings.Contains(name, ".") }
