package doc

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"strings"

	"github.com/rafritts/veratheon-tyrant/internal/limits"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/itempath"
	"github.com/rafritts/veratheon-tyrant/internal/mcp/verb"
	"github.com/rafritts/veratheon-tyrant/internal/obs"
	"github.com/rafritts/veratheon-tyrant/internal/rules"
)

// maxDescription is the longest description a doc carries.
const maxDescription = limits.DescriptionBytes

var (
	pathArg = verb.Arg{Name: "path", Type: verb.String, Required: true, Summary: "The doc, such as finance/reports/q3.pdf."}
	typeArg = verb.Arg{Name: "type", Type: verb.String,
		Summary: "Media type. Left out: worked out from the name and bytes."}
	descriptionArg = verb.Arg{Name: "description", Type: verb.String, Summary: "What the doc is, in a sentence; at most 2000 bytes."}
	sourcesArg     = verb.Arg{Name: "sources", Type: verb.List, Summary: "What this was made from: at most 20 paths, tables, #references or plain text."}
	declareArg     = verb.Arg{Name: "declare", Type: verb.String,
		Summary: "Your reason to break a Rule on purpose; recorded. At most 500 bytes."}
	bytesArg = verb.Arg{Name: "bytes", Type: verb.String, Required: true,
		Summary: "The file, base64, at most 512 KB decoded."}
	basedOnArg = verb.Arg{Name: "based_on", Type: verb.Integer, Required: true, Summary: "The version you read."}
)

// needPath reads a required doc path.
func needPath(args verb.Args) (string, error) {
	p, err := args.Need("path")
	if err != nil {
		return "", err
	}
	return itempath.Clean("path", p)
}

// optPath reads a doc path that may be left out ("" then).
func optPath(args verb.Args) (string, error) {
	p, err := args.String("path")
	if err != nil || strings.TrimSpace(p) == "" {
		return "", err
	}
	return itempath.Clean("path", p)
}

// optType reads the type argument, as a bare media type in lower case.
func optType(args verb.Args) (string, error) {
	t, err := args.String("type")
	if err != nil || strings.TrimSpace(t) == "" {
		return "", err
	}
	mt, ok := cleanType(t)
	if !ok {
		return "", obs.E(obs.BadRequest, "argument type must be a media type such as application/pdf", nil)
	}
	return mt, nil
}

func optDescription(args verb.Args) (string, bool, error) {
	d, err := args.String("description")
	if err != nil {
		return "", false, err
	}
	d = strings.TrimSpace(d)
	if len(d) > maxDescription {
		return "", false, obs.Ef(obs.BadRequest, nil, "argument description is over %d bytes", maxDescription)
	}
	return d, args.Has("description"), nil
}

// optSources reads sources: a list of strings, or one string.
func optSources(args verb.Args) ([]string, error) {
	if s, ok := args["sources"].(string); ok {
		if strings.TrimSpace(s) == "" {
			return nil, nil
		}
		return []string{s}, nil
	}
	list, err := args.List("sources")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil, obs.E(obs.BadRequest, "argument sources must be a list of strings", nil)
		}
		if strings.TrimSpace(s) != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func optDeclare(args verb.Args) (string, error) {
	s, err := args.String("declare")
	if err != nil {
		return "", err
	}
	s = strings.TrimSpace(s)
	if args.Has("declare") && s == "" {
		return "", obs.E(obs.BadRequest, "argument declare must say why the Rule is broken on purpose", nil)
	}
	if len(s) > rules.MaxReason {
		return "", obs.Ef(obs.BadRequest, nil, "argument declare is over %d bytes", rules.MaxReason)
	}
	return s, nil
}

// needBasedOn reads a required based_on.
func needBasedOn(args verb.Args) (int, error) {
	v, err := args.Int("based_on", 0)
	if err != nil {
		return 0, err
	}
	if v < 1 {
		return 0, obs.E(obs.BadRequest, "argument based_on is required: the version you read", nil)
	}
	return v, nil
}

// inline is bytes sent in the call, decoded, with their hash.
type inline struct {
	data   []byte
	sha256 string
}

// needBytes decodes the bytes argument. Standard and URL-safe base64 are
// both accepted, padded or not, and white space is ignored, because bots
// send all of these.
func needBytes(args verb.Args) (inline, error) {
	s, err := args.Need("bytes")
	if err != nil {
		return inline{}, err
	}
	// Base64 is 4/3 the size of what it carries; twice the limit leaves
	// room for line breaks without decoding a pile first.
	if len(s) > 2*MaxInline {
		return inline{}, obs.Ef(obs.TooLarge, nil, "argument bytes is over %d bytes once decoded", MaxInline)
	}
	s = strings.Join(strings.Fields(s), "")
	s = strings.TrimRight(s, "=")
	enc := base64.RawStdEncoding
	if strings.ContainsAny(s, "-_") {
		enc = base64.RawURLEncoding
	}
	data, err := enc.DecodeString(s)
	if err != nil {
		return inline{}, obs.E(obs.BadRequest, "argument bytes is not base64", nil)
	}
	if len(data) > MaxInline {
		return inline{}, obs.Ef(obs.TooLarge, nil, "argument bytes is over %d bytes once decoded", MaxInline)
	}
	if len(data) == 0 {
		return inline{}, obs.E(obs.BadRequest, "argument bytes holds no bytes", nil)
	}
	sum := sha256.Sum256(data)
	return inline{data: data, sha256: hex.EncodeToString(sum[:])}, nil
}
