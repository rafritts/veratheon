// Package identity is the three credentials: the PAT every bot and agent
// carries, the one-time code that lets an agent request one, and the human's
// Supabase token. See VERATHEON_APP.md section 4.
package identity

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/obs"
)

// A PAT is  vth_pat_<workspace>_<secret>_<mac>
//
//	workspace  the workspace id (a UUID) as 32 lower-case hex digits
//	secret     32 random bytes, base32, lower case, no padding (52 characters)
//	mac        the first 10 bytes of HMAC-SHA256 over everything before it,
//	           keyed with a secret only the service holds (16 characters)
//
// The mac is not what authenticates the caller: that is the secret, whose
// hash is in the workspace file. The mac lets the service throw away a
// forged or mistyped PAT by arithmetic alone, before any workspace file is
// pulled from storage.
const patPrefix = "vth_pat_"

const (
	secretBytes = 32
	macBytes    = 10
)

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// PATSigner makes and checks PATs. The key is the PAT signing secret.
type PATSigner struct {
	key []byte
}

// NewPATSigner refuses a key too short to be a real secret, so that a
// missing environment variable cannot quietly produce forgeable PATs.
func NewPATSigner(key []byte) (*PATSigner, error) {
	if len(key) < 32 {
		return nil, obs.E(obs.Internal, "PAT signing secret must be at least 32 bytes", nil)
	}
	return &PATSigner{key: append([]byte(nil), key...)}, nil
}

// PAT is a PAT that has passed the arithmetic check. It is not yet known to
// belong to anyone: Hash must still be found in the workspace file.
type PAT struct {
	WorkspaceID string // canonical UUID form, with hyphens
	Hash        string // what the workspace file stores
}

// Issue makes a new PAT for a workspace. The token is returned once and is
// never stored; hash is what goes in the workspace file.
func (s *PATSigner) Issue(workspaceID string) (token, hash string, err error) {
	ws, ok := compactUUID(workspaceID)
	if !ok {
		return "", "", obs.E(obs.Internal, "workspace id is not a UUID", nil)
	}
	secret := make([]byte, secretBytes)
	if _, err := rand.Read(secret); err != nil {
		return "", "", obs.E(obs.Internal, "read random bytes", err)
	}
	body := patPrefix + ws + "_" + strings.ToLower(b32.EncodeToString(secret))
	token = body + "_" + s.mac(body)
	return token, HashPAT(token), nil
}

// Parse checks a presented PAT's shape and mac. Every failure is the same
// obs.BadCredential, so the answer tells a guesser nothing.
func (s *PATSigner) Parse(token string) (PAT, error) {
	bad := obs.E(obs.BadCredential, "PAT failed the arithmetic check", nil)
	token = strings.TrimSpace(token)
	rest, ok := strings.CutPrefix(token, patPrefix)
	if !ok {
		return PAT{}, bad
	}
	parts := strings.Split(rest, "_")
	if len(parts) != 3 {
		return PAT{}, bad
	}
	ws, ok := expandUUID(parts[0])
	if !ok {
		return PAT{}, bad
	}
	body := patPrefix + parts[0] + "_" + parts[1]
	if !hmac.Equal([]byte(parts[2]), []byte(s.mac(body))) {
		return PAT{}, bad
	}
	return PAT{WorkspaceID: ws, Hash: HashPAT(token)}, nil
}

func (s *PATSigner) mac(body string) string {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte(body))
	return strings.ToLower(b32.EncodeToString(h.Sum(nil)[:macBytes]))
}

// DeriveKey returns a key for another use of the signing secret, such as
// record's confirmation codes. Each purpose gets its own key, so nothing
// made with one can pass as a PAT mac or as another purpose's.
func (s *PATSigner) DeriveKey(purpose string) []byte {
	h := hmac.New(sha256.New, s.key)
	h.Write([]byte("veratheon derived key\x00" + purpose))
	return h.Sum(nil)
}

// HashPAT is how a PAT is stored. The secret inside a PAT is long and
// random, so a plain fast hash is the right choice: there is nothing to
// brute-force.
func HashPAT(token string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(token)))
	return hex.EncodeToString(sum[:])
}

// LooksLikePAT reports whether a string is shaped like a PAT, without
// checking it. It is for scrubbing: a PAT must never reach a log.
func LooksLikePAT(s string) bool { return strings.Contains(s, patPrefix) }

func compactUUID(id string) (string, bool) {
	c := strings.ToLower(strings.ReplaceAll(id, "-", ""))
	if len(c) != 32 || len(id) != 36 {
		return "", false
	}
	if _, err := hex.DecodeString(c); err != nil {
		return "", false
	}
	return c, true
}

func expandUUID(c string) (string, bool) {
	if len(c) != 32 || c != strings.ToLower(c) {
		return "", false
	}
	if _, err := hex.DecodeString(c); err != nil {
		return "", false
	}
	return c[0:8] + "-" + c[8:12] + "-" + c[12:16] + "-" + c[16:20] + "-" + c[20:32], true
}
