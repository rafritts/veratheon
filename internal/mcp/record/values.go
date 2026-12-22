package record

import (
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rafritts/veratheon-tyrant/internal/sqlquote"
)

// cell is how a value is shown to a bot: short, one line, NULL spelt out.
// cut reports whether it was shortened to max runes.
func cell(v any, max int) (s string, cut bool) {
	switch x := v.(type) {
	case nil:
		return "NULL", false
	case int64:
		return strconv.FormatInt(x, 10), false
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), false
	case bool:
		if x {
			return "1", false
		}
		return "0", false
	case []byte:
		return "<blob " + plural(len(x), "byte") + ">", false
	case time.Time:
		return x.UTC().Format("2006-01-02 15:04:05"), false
	case string:
		return shorten(oneLine(x), max)
	}
	return "?", false
}

// literal is how a value is shown inside an example: strings quoted.
func literal(v any, max int) string {
	if s, ok := v.(string); ok {
		t, cut := shorten(oneLine(s), max)
		if cut {
			return strconv.Quote(strings.TrimSuffix(t, "…")) + "…"
		}
		return strconv.Quote(t)
	}
	s, _ := cell(v, max)
	return s
}

func oneLine(s string) string {
	if !strings.ContainsAny(s, "\n\r\t") {
		return s
	}
	return strings.NewReplacer("\r\n", "⏎", "\n", "⏎", "\r", "⏎", "\t", " ").Replace(s)
}

// shorten cuts s to max runes, ending with "…" when it did.
func shorten(s string, max int) (string, bool) {
	if utf8.RuneCountInString(s) <= max {
		return s, false
	}
	r := []rune(s)
	return string(r[:max-1]) + "…", true
}

// sqlLiteral writes a value as SQL, for a ready-to-send next call.
func sqlLiteral(v any) (string, bool) {
	switch x := v.(type) {
	case nil:
		return "NULL", true
	case int64:
		return strconv.FormatInt(x, 10), true
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), true
	case string:
		if len(x) > 60 || strings.ContainsAny(x, "\n\r") {
			return "", false
		}
		return sqlquote.String(x), true
	}
	return "", false
}

// jsonValue is a value as stored in history: JSON's own types, with a blob
// as {"blob_hex": "…"} so it cannot be mistaken for text.
func jsonValue(v any) any {
	switch x := v.(type) {
	case []byte:
		return map[string]string{"blob_hex": hex.EncodeToString(x)}
	case time.Time:
		return x.UTC().Format(time.RFC3339Nano)
	}
	return v
}

// jsonObject encodes names and values as one JSON object, keeping the
// order of the columns.
func jsonObject(names []string, vals []any) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, n := range names {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(n)
		b.Write(k)
		b.WriteByte(':')
		var v any
		if i < len(vals) {
			v = vals[i]
		}
		enc, err := json.Marshal(jsonValue(v))
		if err != nil {
			enc = []byte("null")
		}
		b.Write(enc)
	}
	b.WriteByte('}')
	return b.String()
}

// count writes a number with thousands separators: 48,211.
func count(n int64) string {
	s := strconv.FormatInt(n, 10)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, c := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(c)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return count(int64(n)) + " " + word + "s"
}
