package password

import (
	"encoding/base64"
	"errors"
	"strconv"
	"strings"

	"go.g3deon.com/pkgs/fault"
)

const (
	saltLen = 16
	keyLen  = 32

	minSaltLen = 8
	maxSaltLen = 64
	minKeyLen  = 16
	maxKeyLen  = 64

	// The longest valid stored hash (the largest parameters, a 64-byte salt and key) is 209 bytes;
	// 512 leaves room. Anything longer is refused before it is split, so a corrupt column cannot make
	// the decoder work on megabytes.
	maxEncodedLen = 512

	scheme  = "argon2id"
	version = "v=19" // Argon2 version 0x13, the only one RFC 9106 defines
)

// The reasons of ErrInvalidHash are this closed set, fixed words without digits: a program may
// switch on them, and none of them can quote the stored text.
const (
	reasonMalformed   = "Malformed hash"
	reasonTooLong     = "Too long"
	reasonNotArgon2id = "Not Argon2id"
	reasonVersion     = "Unsupported version"
	reasonParameters  = "Malformed parameters"
	reasonRange       = "Parameter out of range"
	reasonSalt        = "Malformed salt"
	reasonKey         = "Malformed key"
	reasonSaltLength  = "Salt length out of range"
	reasonKeyLength   = "Key length out of range"
)

const (
	maxThreads = 255 // what a uint8 holds

	fieldSeparator = "$"
	paramSeparator = ","
	wantPieces     = 6 // "", scheme, version, parameters, salt, key
	wantParams     = 3

	memoryPrefix     = "m="
	iterationsPrefix = "t="
	threadsPrefix    = "p="
)

// phc is a stored hash taken apart.
type phc struct {
	memory     uint32
	iterations uint32
	threads    uint8
	salt       []byte
	key        []byte
}

// encode is the PHC string: standard base64 without padding, parameters in the order m, t, p.
func (p phc) encode() string {
	var b strings.Builder
	b.WriteString("$" + scheme + "$" + version + "$")
	b.WriteString(memoryPrefix + strconv.FormatUint(uint64(p.memory), 10) + paramSeparator)
	b.WriteString(iterationsPrefix + strconv.FormatUint(uint64(p.iterations), 10) + paramSeparator)
	b.WriteString(threadsPrefix + strconv.FormatUint(uint64(p.threads), 10))
	b.WriteString(fieldSeparator + base64.RawStdEncoding.EncodeToString(p.salt))
	b.WriteString(fieldSeparator + base64.RawStdEncoding.EncodeToString(p.key))
	return b.String()
}

// decode is strict on purpose: one hash has one spelling, and every range is checked here, before
// argon2 allocates anything for what a database column says. The error never quotes the text.
func decode(encoded string) (phc, error) {
	if len(encoded) > maxEncodedLen {
		return phc{}, invalidHash(reasonTooLong)
	}
	pieces := strings.Split(encoded, fieldSeparator)
	if len(pieces) != wantPieces || pieces[0] != "" {
		return phc{}, invalidHash(reasonMalformed)
	}
	if pieces[1] != scheme {
		return phc{}, invalidHash(reasonNotArgon2id)
	}
	if pieces[2] != version {
		return phc{}, invalidHash(reasonVersion)
	}
	p, err := decodeParams(pieces[3])
	if err != nil {
		return phc{}, err
	}
	if p.salt, err = decodeBase64(pieces[4], reasonSalt, reasonSaltLength, minSaltLen, maxSaltLen); err != nil {
		return phc{}, err
	}
	if p.key, err = decodeBase64(pieces[5], reasonKey, reasonKeyLength, minKeyLen, maxKeyLen); err != nil {
		return phc{}, err
	}
	return p, nil
}

func decodeParams(text string) (phc, error) {
	pieces := strings.Split(text, paramSeparator)
	if len(pieces) != wantParams {
		return phc{}, invalidHash(reasonParameters)
	}
	var values [wantParams]uint64
	for i, prefix := range [wantParams]string{memoryPrefix, iterationsPrefix, threadsPrefix} {
		digits, ok := strings.CutPrefix(pieces[i], prefix)
		if !ok {
			return phc{}, invalidHash(reasonParameters)
		}
		// ParseUint takes "02" for 2, and one number has one spelling.
		if len(digits) > 1 && digits[0] == '0' {
			return phc{}, invalidHash(reasonParameters)
		}
		n, err := strconv.ParseUint(digits, 10, 32)
		switch {
		case errors.Is(err, strconv.ErrRange):
			return phc{}, invalidHash(reasonRange)
		case err != nil:
			return phc{}, invalidHash(reasonParameters)
		}
		values[i] = n
	}
	memory, iterations, threads := values[0], values[1], values[2]
	if threads < 1 || threads > maxThreads ||
		iterations < 1 || iterations > maxIterations ||
		memory < minMemoryPerLane*threads || memory > maxMemory {
		return phc{}, invalidHash(reasonRange)
	}
	return phc{memory: uint32(memory), iterations: uint32(iterations), threads: uint8(threads)}, nil
}

// decodeBase64 accepts only the canonical spelling: base64's decoder skips line breaks and ignores
// the spare bits of the last character, so the text is encoded back and must be the one given.
func decodeBase64(text, badReason, badLength string, minLen, maxLen int) ([]byte, error) {
	b, err := base64.RawStdEncoding.DecodeString(text)
	if err != nil || base64.RawStdEncoding.EncodeToString(b) != text {
		return nil, invalidHash(badReason)
	}
	if len(b) < minLen || len(b) > maxLen {
		return nil, invalidHash(badLength)
	}
	return b, nil
}

func invalidHash(reason string) error {
	return fault.New(ErrInvalidHash, "reason", reason)
}
