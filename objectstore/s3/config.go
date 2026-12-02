package s3

import (
	"net/url"
	"strings"

	"go.g3deon.com/pkgs/fault"
	"go.g3deon.com/pkgs/objectstore"
)

// The defaults repeat the default tags of Config: a struct built by hand and passed to Open never goes
// through config, so Open fills a zero field itself.
const (
	defaultRegion      = "us-east-1"
	defaultPartSizeMiB = 8
	defaultConcurrency = 2

	// S3's part limits: a part is 5 MiB to 5 GiB.
	minPartSizeMiB = 5
	maxPartSizeMiB = 5120
	maxConcurrency = 64
	// maxPartsInFlightMiB bounds PartSizeMiB x Concurrency: the library allocates that many bytes in
	// one piece at the start of every large Put.
	maxPartsInFlightMiB = 256

	maxRegionBytes      = 32
	minBucketBytes      = 3
	maxBucketBytes      = 63
	maxAccessKeyIDBytes = 128
)

// Config is the store's section of a program's configuration; config fills it. A zero Region,
// PartSizeMiB or Concurrency takes the default in its tag, whether it was left out of a struct built
// by hand or set to 0 explicitly in the environment or the YAML file: Open cannot tell the two apart.
//
// SecretAccessKey is read from the environment or sealed in the stage file; the access key ID is not
// a secret to config, and it prints with the Config, but it never reaches an error or the store's
// logs.
type Config struct {
	// Endpoint is the server's URL, "http://127.0.0.1:9000" or Cloudflare R2's
	// "https://<account>.r2.cloudflarestorage.com"; empty means AWS S3 for Region. It may hold a scheme,
	// a host and a port, and nothing else.
	Endpoint string `env:"OBJECTSTORE_S3_ENDPOINT"          yaml:"endpoint"`
	// Region is the signing region; "auto" for Cloudflare R2.
	Region string `env:"OBJECTSTORE_S3_REGION"            yaml:"region"          default:"us-east-1"`
	// Bucket must exist: Open checks it and never creates it.
	Bucket          string `env:"OBJECTSTORE_S3_BUCKET"            yaml:"bucket"          required:"true"`
	AccessKeyID     string `env:"OBJECTSTORE_S3_ACCESS_KEY_ID"     yaml:"accessKeyID"     required:"true"`
	SecretAccessKey Secret `env:"OBJECTSTORE_S3_SECRET_ACCESS_KEY" yaml:"secretAccessKey" required:"true"`
	// PathStyle true puts the bucket in the URL's path ("host/bucket/key"), which MinIO and most
	// self-hosted stores need. False leaves the choice to the library: the bucket in the host name
	// where the server is AWS S3 (and a few others that require it), and in the path where the host
	// name could not work, such as a bucket with dots over https or an address with no wildcard DNS.
	PathStyle bool `env:"OBJECTSTORE_S3_PATH_STYLE"        yaml:"pathStyle"       default:"false"`
	// PartSizeMiB is the size of an upload's parts, and of the buffer a Put fills to tell a small
	// object from a large one.
	PartSizeMiB int `env:"OBJECTSTORE_S3_PART_SIZE_MIB"     yaml:"partSizeMiB"     default:"8"`
	// Concurrency is how many parts of one large upload are sent at once. PartSizeMiB times
	// Concurrency is at most 256, the MiB a large Put holds in memory.
	Concurrency int `env:"OBJECTSTORE_S3_CONCURRENCY"       yaml:"concurrency"     default:"2"`
}

// validated fills the zero fields with the defaults, then refuses a setting out of range
// (objectstore.ErrInvalidConfig), in the order of the fields. The fault names the setting and a
// reason, never the value: a setting pasted in the wrong place may be a secret, and an endpoint may
// carry credentials.
func (c Config) validated() (Config, error) {
	if c.Region == "" {
		c.Region = defaultRegion
	}
	if c.PartSizeMiB == 0 {
		c.PartSizeMiB = defaultPartSizeMiB
	}
	if c.Concurrency == 0 {
		c.Concurrency = defaultConcurrency
	}
	if c.Endpoint != "" {
		if reason := endpointReason(c.Endpoint); reason != "" {
			return Config{}, invalid("Endpoint", reason)
		}
	}
	switch {
	case !validRegion(c.Region):
		return Config{}, invalid("Region", "Not a region")
	case c.Bucket == "":
		return Config{}, invalid("Bucket", "Empty")
	case !validBucket(c.Bucket):
		return Config{}, invalid("Bucket", "Not a bucket name")
	case c.AccessKeyID == "":
		return Config{}, invalid("AccessKeyID", "Empty")
	case len(c.AccessKeyID) > maxAccessKeyIDBytes:
		return Config{}, invalid("AccessKeyID", "Too long")
	case !printableASCII(c.AccessKeyID):
		return Config{}, invalid("AccessKeyID", "Not printable ASCII")
	case c.SecretAccessKey.Reveal() == "":
		return Config{}, invalid("SecretAccessKey", "Empty")
	// A Secret built by hand (NewSecret) skips UnmarshalText's check, so Open repeats it: a sealed text
	// would be signed with as if it were the key.
	case strings.Contains(c.SecretAccessKey.Reveal(), sealedMark):
		return Config{}, invalid("SecretAccessKey", "Sealed text")
	case c.PartSizeMiB < minPartSizeMiB:
		return Config{}, invalid("PartSizeMiB", "below the minimum")
	case c.PartSizeMiB > maxPartSizeMiB:
		return Config{}, invalid("PartSizeMiB", "above the maximum")
	case c.Concurrency < 1:
		return Config{}, invalid("Concurrency", "below the minimum")
	case c.Concurrency > maxConcurrency:
		return Config{}, invalid("Concurrency", "above the maximum")
	case c.PartSizeMiB*c.Concurrency > maxPartsInFlightMiB:
		return Config{}, invalid("Concurrency", "Part size times concurrency above 256 MiB")
	}
	return c, nil
}

// invalid keeps its reasons to fixed words that never hold the setting's value (see validated); one
// may name a limit.
func invalid(setting, reason string) error {
	return fault.New(objectstore.ErrInvalidConfig, "setting", setting, "reason", reason)
}

// endpointReason is why endpoint is refused, or "" when it is a scheme, a host and perhaps a port.
// It never builds an error from url.Parse's, whose text quotes the whole URL, user info included.
func endpointReason(endpoint string) string {
	u, err := url.Parse(endpoint)
	switch {
	case err != nil:
		return "Not a URL"
	case u.Scheme != "http" && u.Scheme != "https":
		return "Not http or https"
	case u.Hostname() == "":
		return "Not a URL"
	case u.User != nil:
		return "Has credentials"
	case u.Path != "" && u.Path != "/":
		return "Has a path"
	// A bare "?" or "#" leaves RawQuery and Fragment empty, so the text is checked, not the fields.
	case strings.ContainsAny(endpoint, "?#"):
		return "Not a URL"
	}
	return ""
}

// validRegion is [a-z0-9-], 1 to 32 bytes.
func validRegion(region string) bool {
	if region == "" || len(region) > maxRegionBytes {
		return false
	}
	for i := 0; i < len(region); i++ {
		if c := region[i]; !isLower(c) && !isDigit(c) && c != '-' {
			return false
		}
	}
	return true
}

// validBucket is S3's naming: 3 to 63 bytes of [a-z0-9.-] that start and end with a letter or digit.
func validBucket(bucket string) bool {
	if len(bucket) < minBucketBytes || len(bucket) > maxBucketBytes {
		return false
	}
	for i := 0; i < len(bucket); i++ {
		c := bucket[i]
		if !isLower(c) && !isDigit(c) && c != '.' && c != '-' {
			return false
		}
	}
	alnum := func(c byte) bool { return isLower(c) || isDigit(c) }
	return alnum(bucket[0]) && alnum(bucket[len(bucket)-1])
}

// printableASCII is every byte in 0x20 to 0x7E.
func printableASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] > 0x7E {
			return false
		}
	}
	return true
}

func isLower(c byte) bool { return 'a' <= c && c <= 'z' }
func isDigit(c byte) bool { return '0' <= c && c <= '9' }
