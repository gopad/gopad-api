package token

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"math/big"
	"strings"
)

// Access tokens are opaque credentials for scripts, CI and the CLI. They look
// like <prefix>_<kind>_<random><checksum>: the prefix lets secret scanners
// find a leaked one, the kind says who owns it, the checksum lets a server
// refuse a mistyped one without a lookup. Only the SHA-256 of the whole token
// and a short display prefix are ever stored, the token itself is shown once.
const (
	// AccessPrefix is the prefix of every access token.
	AccessPrefix = "gpt"

	// KindPersonal is the kind of a token of a person.
	KindPersonal = "pat"

	// KindService is the kind of a token of a service account.
	KindService = "sat"

	randomLength   = 32
	checksumLength = 6
	displayLength  = 4

	alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
)

var (
	// ErrInvalidAccessToken is returned for anything that is not an access
	// token of this format.
	ErrInvalidAccessToken = errors.New("invalid access token")

	// ErrUnknownKind is returned when a token is asked for with another kind
	// than personal or service.
	ErrUnknownKind = errors.New("unknown access token kind")
)

// Access is a freshly generated access token, Secret is shown to the person
// once and is never kept, Hash and Prefix are what the store keeps.
type Access struct {
	// Secret is the whole token.
	Secret string

	// Prefix is the non-secret part that identifies the token in a list.
	Prefix string

	// Hash is the hex SHA-256 of the token.
	Hash string
}

// NewAccess generates an access token of the given kind.
func NewAccess(kind string) (*Access, error) {
	if kind != KindPersonal && kind != KindService {
		return nil, ErrUnknownKind
	}

	random, err := randomString(randomLength)

	if err != nil {
		return nil, err
	}

	head := AccessPrefix + "_" + kind + "_" + random
	secret := head + checksum(head)

	return &Access{
		Secret: secret,
		Prefix: AccessPrefix + "_" + kind + "_" + random[:displayLength],
		Hash:   HashAccess(secret),
	}, nil
}

// IsAccess reports whether a credential has the shape of an access token,
// whatever its checksum says, so that it is not mistaken for a session token.
func IsAccess(value string) bool {
	return strings.HasPrefix(value, AccessPrefix+"_")
}

// ParseAccess checks the structure and the checksum of an access token and
// returns its kind. It touches no storage and is the cheap first refusal of a
// mistyped or invented token.
func ParseAccess(value string) (string, error) {
	parts := strings.SplitN(value, "_", 3)

	if len(parts) != 3 || parts[0] != AccessPrefix {
		return "", ErrInvalidAccessToken
	}

	kind, rest := parts[1], parts[2]

	if kind != KindPersonal && kind != KindService {
		return "", ErrInvalidAccessToken
	}

	if len(rest) != randomLength+checksumLength {
		return "", ErrInvalidAccessToken
	}

	head := AccessPrefix + "_" + kind + "_" + rest[:randomLength]

	if subtle.ConstantTimeCompare([]byte(rest[randomLength:]), []byte(checksum(head))) != 1 {
		return "", ErrInvalidAccessToken
	}

	return kind, nil
}

// HashAccess returns the hex SHA-256 of an access token.
func HashAccess(value string) string {
	sum := sha256.Sum256([]byte(value))

	return hex.EncodeToString(sum[:])
}

// EqualHash compares two hashes in constant time.
func EqualHash(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

// checksum is the CRC-32 of the head in base 62, always checksumLength long.
func checksum(head string) string {
	sum := new(big.Int).SetUint64(uint64(crc32.ChecksumIEEE([]byte(head))))
	base := big.NewInt(int64(len(alphabet)))
	out := make([]byte, checksumLength)

	for i := checksumLength - 1; i >= 0; i-- {
		mod := new(big.Int)
		sum.DivMod(sum, base, mod)
		out[i] = alphabet[mod.Int64()]
	}

	return string(out)
}

func randomString(length int) (string, error) {
	limit := big.NewInt(int64(len(alphabet)))
	out := make([]byte, length)

	for i := range out {
		n, err := rand.Int(rand.Reader, limit)

		if err != nil {
			return "", err
		}

		out[i] = alphabet[n.Int64()]
	}

	return string(out), nil
}
