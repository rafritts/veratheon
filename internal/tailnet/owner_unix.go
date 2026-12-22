package tailnet

import (
	"os"
	"syscall"
)

// ownerOf is the account that owns a file, when the system says.
func ownerOf(fi os.FileInfo) (int, bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}
