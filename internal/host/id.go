package host

import "github.com/rafritts/veratheon-tyrant/internal/obs"

// maxIDLen keeps a workspace directory name well inside any file system's
// limit on one path element.
const maxIDLen = 128

// validID reports whether a workspace id can name a cache directory. Ids
// come from credentials, so anything that could step outside Dir, hide
// among this package's "."-prefixed scratch names, or surprise a shell is
// refused.
func validID(id string) bool {
	if id == "" || len(id) > maxIDLen || id[0] == '.' {
		return false
	}
	for i := 0; i < len(id); i++ {
		b := id[i]
		switch {
		case b >= 'a' && b <= 'z', b >= 'A' && b <= 'Z', b >= '0' && b <= '9':
		case b == '-', b == '_', b == '.':
		default:
			return false
		}
	}
	return true
}

// CheckID refuses a workspace id that cannot name a cache directory, so a
// caller can turn it away before taking the lock for it.
func CheckID(id string) error {
	if !validID(id) {
		return obs.E(obs.BadRequest, "workspace id is not usable as a cache path", nil)
	}
	return nil
}
