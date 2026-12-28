package token

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestNewAccess(t *testing.T) {
	for _, kind := range []string{KindPersonal, KindService} {
		access, err := NewAccess(kind)
		require.NoError(t, err)

		require.True(t, strings.HasPrefix(access.Secret, "gpt_"+kind+"_"))
		require.Len(t, access.Secret, len("gpt_")+len(kind)+1+randomLength+checksumLength)
		require.True(t, strings.HasPrefix(access.Secret, access.Prefix))
		require.NotContains(t, access.Prefix, access.Secret[len(access.Secret)-checksumLength:])
		require.Equal(t, HashAccess(access.Secret), access.Hash)
		require.NotContains(t, access.Hash, access.Secret)

		parsed, err := ParseAccess(access.Secret)
		require.NoError(t, err)
		require.Equal(t, kind, parsed)
	}

	_, err := NewAccess("nope")
	require.ErrorIs(t, err, ErrUnknownKind)
}

func TestAccessIsUnique(t *testing.T) {
	a, err := NewAccess(KindPersonal)
	require.NoError(t, err)

	b, err := NewAccess(KindPersonal)
	require.NoError(t, err)

	require.NotEqual(t, a.Secret, b.Secret)
	require.NotEqual(t, a.Hash, b.Hash)
}

func TestParseAccessRefuses(t *testing.T) {
	access, err := NewAccess(KindPersonal)
	require.NoError(t, err)

	flipped := []byte(access.Secret)
	flipped[len(flipped)-1] ^= 1

	for name, value := range map[string]string{
		"empty":        "",
		"jwt":          "abc.def.ghi",
		"no kind":      "gpt_xyz",
		"unknown kind": "gpt_foo_" + strings.Repeat("a", randomLength+checksumLength),
		"short":        access.Secret[:len(access.Secret)-1],
		"long":         access.Secret + "a",
		"wrong prefix": "abc" + access.Secret[3:],
		"bad checksum": string(flipped),
		"swapped kind": strings.Replace(access.Secret, "_pat_", "_sat_", 1),
	} {
		_, err := ParseAccess(value)
		require.ErrorIs(t, err, ErrInvalidAccessToken, name)
	}
}

func TestIsAccessAndEqualHash(t *testing.T) {
	require.True(t, IsAccess("gpt_pat_x"))
	require.False(t, IsAccess("eyJhbGciOi"))

	require.True(t, EqualHash(HashAccess("a"), HashAccess("a")))
	require.False(t, EqualHash(HashAccess("a"), HashAccess("b")))
}
