// Package push implements RFC 8291 (aes128gcm) Web Push encryption, RFC 8292
// VAPID JWT signing, and encrypted notification delivery to subscribed browsers.
package push

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"math/big"

	"github.com/rafritts/veratheon/internal/obs"
)

const recordSize = 4096

func b64u(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }

func unb64u(s string) ([]byte, error) {
	if s == "" {
		return nil, obs.E(obs.BadRequest, "empty base64url", nil)
	}
	return base64.RawURLEncoding.DecodeString(trimEq(s))
}

func trimEq(s string) string {
	for len(s) > 0 && s[len(s)-1] == '=' {
		s = s[:len(s)-1]
	}
	return s
}

func hmacSHA256(key, data []byte) []byte {
	h := hmac.New(sha256.New, key)
	h.Write(data)
	return h.Sum(nil)
}

// Keys holds a browser PushSubscription's p256dh and auth secrets (base64url).
type Keys struct {
	P256DH string `json:"p256dh"`
	Auth   string `json:"auth"`
}

// VAPIDKeys holds this host's P-256 VAPID key pair in base64url form.
type VAPIDKeys struct {
	PublicKey  string `json:"publicKey"`
	PrivateKey string `json:"privateKey"`
}

// GenerateVAPID creates a fresh P-256 VAPID key pair.
func GenerateVAPID() (VAPIDKeys, error) {
	priv, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return VAPIDKeys{}, err
	}
	return VAPIDKeys{
		PublicKey:  b64u(priv.PublicKey().Bytes()),
		PrivateKey: b64u(priv.Bytes()),
	}, nil
}

// ParseVAPIDPrivate reconstructs an *ecdsa.PrivateKey from stored VAPIDKeys.
func ParseVAPIDPrivate(k VAPIDKeys) (*ecdsa.PrivateKey, error) {
	privBytes, err := unb64u(k.PrivateKey)
	if err != nil || len(privBytes) != 32 {
		return nil, obs.E(obs.BadRequest, "invalid VAPID private key", err)
	}
	ecdhPriv, err := ecdh.P256().NewPrivateKey(privBytes)
	if err != nil {
		return nil, obs.E(obs.BadRequest, "invalid VAPID private key", err)
	}
	derivedPub := ecdhPriv.PublicKey().Bytes()
	pubBytes, err := unb64u(k.PublicKey)
	if err != nil || len(pubBytes) != 65 || pubBytes[0] != 4 || string(pubBytes) != string(derivedPub) {
		return nil, obs.E(obs.BadRequest, "invalid VAPID public key", err)
	}
	x := new(big.Int).SetBytes(pubBytes[1:33])
	y := new(big.Int).SetBytes(pubBytes[33:65])
	d := new(big.Int).SetBytes(privBytes)
	return &ecdsa.PrivateKey{
		PublicKey: ecdsa.PublicKey{Curve: elliptic.P256(), X: x, Y: y},
		D:         d,
	}, nil
}

// SignVAPIDJWT signs an ES256 RFC 8292 JWT token for audience.
func SignVAPIDJWT(audience, subject string, key *ecdsa.PrivateKey, exp int64) (string, error) {
	headBytes, _ := json.Marshal(map[string]string{"typ": "JWT", "alg": "ES256"})
	claimBytes, _ := json.Marshal(map[string]any{"aud": audience, "exp": exp, "sub": subject})
	unsigned := b64u(headBytes) + "." + b64u(claimBytes)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	rb := r.Bytes()
	sb := s.Bytes()
	copy(sig[32-len(rb):32], rb)
	copy(sig[64-len(sb):64], sb)
	return unsigned + "." + b64u(sig), nil
}

// Encrypt seals plaintext for a browser PushSubscription using RFC 8291 (aes128gcm).
// Optional salt (16 bytes) and asPrivate (32 bytes) may be passed for deterministic tests.
func Encrypt(plaintext []byte, keys Keys, salt, asPrivate []byte) ([]byte, error) {
	if len(plaintext) > recordSize-17 {
		return nil, obs.E(obs.TooLarge, "push payload exceeds record size", nil)
	}
	if len(salt) != 0 && len(salt) != 16 {
		return nil, obs.E(obs.BadRequest, "invalid push salt length", nil)
	}
	uaPubBytes, err := unb64u(keys.P256DH)
	if err != nil || len(uaPubBytes) != 65 || uaPubBytes[0] != 4 {
		return nil, obs.E(obs.BadRequest, "invalid p256dh key", err)
	}
	authSecret, err := unb64u(keys.Auth)
	if err != nil || len(authSecret) != 16 {
		return nil, obs.E(obs.BadRequest, "invalid auth secret", err)
	}
	uaPub, err := ecdh.P256().NewPublicKey(uaPubBytes)
	if err != nil {
		return nil, err
	}
	var asPriv *ecdh.PrivateKey
	if len(asPrivate) > 0 {
		asPriv, err = ecdh.P256().NewPrivateKey(asPrivate)
	} else {
		asPriv, err = ecdh.P256().GenerateKey(rand.Reader)
	}
	if err != nil {
		return nil, err
	}
	asPubBytes := asPriv.PublicKey().Bytes()
	ecdhSecret, err := asPriv.ECDH(uaPub)
	if err != nil {
		return nil, err
	}
	if len(salt) == 0 {
		salt = make([]byte, 16)
		if _, err := rand.Read(salt); err != nil {
			return nil, err
		}
	}
	prkKey := hmacSHA256(authSecret, ecdhSecret)
	info := make([]byte, 0, len("WebPush: info\x00")+len(uaPubBytes)+len(asPubBytes)+1)
	info = append(info, "WebPush: info\x00"...)
	info = append(info, uaPubBytes...)
	info = append(info, asPubBytes...)
	info = append(info, 1)
	ikm := hmacSHA256(prkKey, info)

	prk := hmacSHA256(salt, ikm)
	cek := hmacSHA256(prk, []byte("Content-Encoding: aes128gcm\x00\x01"))[:16]
	nonce := hmacSHA256(prk, []byte("Content-Encoding: nonce\x00\x01"))[:12]

	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	padded := make([]byte, len(plaintext)+1)
	copy(padded, plaintext)
	padded[len(plaintext)] = 2 // final record delimiter
	sealed := gcm.Seal(nil, nonce, padded, nil)

	header := make([]byte, 21)
	copy(header[0:16], salt)
	binary.BigEndian.PutUint32(header[16:20], recordSize)
	header[20] = byte(len(asPubBytes))

	out := make([]byte, 0, len(header)+len(asPubBytes)+len(sealed))
	out = append(out, header...)
	out = append(out, asPubBytes...)
	out = append(out, sealed...)
	return out, nil
}
