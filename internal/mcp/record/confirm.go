package record

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"math/bits"
	"strconv"
	"strings"
	"time"
)

// Confirmation codes for risky statements.
//
// A code is stateless: an HMAC, under a key derived from the PAT signing
// secret, over the workspace, the caller, the exact statement text, a
// fingerprint of the rows the statement would change (their keys and
// values before) and an expiry ten minutes on. The preview therefore
// writes nothing to the file, and any machine can check the code. Because
// the fingerprint is in it, a code applies exactly what the preview showed:
// if the rows have changed since, the code no longer matches and a fresh
// preview is given. The code is made one-use by the confirming call itself,
// which records its hash in v_confirmations in the same transaction as the
// change; that call is a write anyway, so this costs nothing.

// ConfirmLasts is how long a confirmation code can be used.
const ConfirmLasts = 10 * time.Minute

var codeEnc = base32.NewEncoding("abcdefghijkmnpqrstuvwxyz23456789").WithPadding(base32.NoPadding)

type codeInput struct {
	workspace, caller, statement, fingerprint string
}

func (c codeInput) mac(key []byte, expiry int64) []byte {
	m := hmac.New(sha256.New, key)
	sum := sha256.Sum256([]byte(c.statement))
	for _, part := range []string{c.workspace, c.caller, hex.EncodeToString(sum[:]), c.fingerprint, strconv.FormatInt(expiry, 10)} {
		m.Write([]byte(part))
		m.Write([]byte{0})
	}
	return m.Sum(nil)[:10]
}

// makeCode returns a code that lapses ConfirmLasts after now.
func makeCode(key []byte, in codeInput, now time.Time) string {
	expiry := now.Add(ConfirmLasts).Unix()
	var e [8]byte
	binary.BigEndian.PutUint64(e[:], uint64(expiry))
	return codeEnc.EncodeToString(e[3:]) + "-" + codeEnc.EncodeToString(in.mac(key, expiry))
}

// codeVerdict is what checking a presented code found.
type codeVerdict int

const (
	codeOK codeVerdict = iota
	codeMalformed
	codeLapsed
	codeMismatch // another statement, another caller, or the rows have changed
)

func checkCode(key []byte, in codeInput, code string, now time.Time) codeVerdict {
	head, tail, ok := strings.Cut(strings.ToLower(strings.TrimSpace(code)), "-")
	if !ok {
		return codeMalformed
	}
	eb, err1 := codeEnc.DecodeString(head)
	mac, err2 := codeEnc.DecodeString(tail)
	if err1 != nil || err2 != nil || len(eb) != 5 || len(mac) != 10 {
		return codeMalformed
	}
	var e [8]byte
	copy(e[3:], eb)
	expiry := int64(binary.BigEndian.Uint64(e[:]))
	if !hmac.Equal(mac, in.mac(key, expiry)) {
		return codeMismatch
	}
	if now.Unix() > expiry {
		return codeLapsed
	}
	return codeOK
}

// codeHash is what v_confirmations keeps of a used code.
func codeHash(code string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(code))))
	return hex.EncodeToString(sum[:])
}

// fingerprint identifies the rows a call would change by their state
// before it: the key and old values of every updated or removed row, the
// number of rows added per table, and every change of shape. New values are
// left out on purpose, so a statement setting a time or a random value
// still confirms. The lines are combined so their order does not count,
// by adding their hashes, so the changes are read once and never held.
func fingerprint(changes *changeLog, shapes []shapeChange) (string, error) {
	var acc [4]uint64
	lines := 0
	add := func(l string) {
		h := sha256.Sum256([]byte(l))
		var carry uint64
		for i := range acc {
			acc[i], carry = bits.Add64(acc[i], binary.LittleEndian.Uint64(h[8*i:]), carry)
		}
		lines++
	}
	added := map[string]int{}
	err := changes.Each(func(c rowChange) error {
		if c.op == opInsert {
			added[c.table]++
			return nil
		}
		add(c.table + "\x00" + c.op.String() + "\x00" + c.key() + "\x00" + jsonObject(c.names, c.old))
		return nil
	})
	if err != nil {
		return "", err
	}
	for t, n := range added {
		add(t + "\x00insert\x00" + strconv.Itoa(n))
	}
	for _, s := range shapes {
		add("shape\x00" + s.kind + "\x00" + s.table + "\x00" + s.renamedTo)
	}
	sum := sha256.New()
	for _, x := range acc {
		_ = binary.Write(sum, binary.LittleEndian, x)
	}
	fmt.Fprintf(sum, "%d", lines)
	return hex.EncodeToString(sum.Sum(nil)), nil
}
