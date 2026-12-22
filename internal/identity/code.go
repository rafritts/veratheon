package identity

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"math/big"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A one-time code is eight characters shown as A1B2-C3D4, from an alphabet
// with no look-alikes: no I, L, O or U, no 0 or 1. It is typed or pasted by
// a human or a bot, so reading it back is forgiving (case, spaces and the
// hyphen do not matter) and making it is strict.
const codeAlphabet = "ABCDEFGHJKMNPQRSTVWXYZ23456789"

const codeLength = 8

// NewCode makes a one-time code. display is what is shown and pasted; hash
// is what Supabase and the workspace file store.
func NewCode() (display, hash string, err error) {
	n := big.NewInt(int64(len(codeAlphabet)))
	raw := make([]byte, codeLength)
	for i := range raw {
		k, err := rand.Int(rand.Reader, n)
		if err != nil {
			return "", "", obs.E(obs.Internal, "read random bytes", err)
		}
		raw[i] = codeAlphabet[k.Int64()]
	}
	display = string(raw[:4]) + "-" + string(raw[4:])
	return display, hashCode(string(raw)), nil
}

// HashCode normalises a code as presented and returns its hash. It returns
// obs.BadCredential for anything that cannot be a code, so a malformed one
// is refused without asking Supabase.
func HashCode(presented string) (string, error) {
	var b strings.Builder
	for _, r := range strings.ToUpper(presented) {
		switch {
		case r == '-' || r == ' ' || r == '\t' || r == '\n':
			continue
		case strings.ContainsRune(codeAlphabet, r):
			b.WriteRune(r)
		default:
			return "", obs.E(obs.BadCredential, "one-time code has a character no code contains", nil)
		}
	}
	if b.Len() != codeLength {
		return "", obs.E(obs.BadCredential, "one-time code has the wrong length", nil)
	}
	return hashCode(b.String()), nil
}

func hashCode(normalised string) string {
	sum := sha256.Sum256([]byte("vth_code:" + normalised))
	return hex.EncodeToString(sum[:])
}
