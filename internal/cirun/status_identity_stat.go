//go:build darwin || linux

package cirun

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
)

// fileIdentity lives behind the same platforms as its receiptIdentity callers,
// so a build for any other OS does not carry it unused.
func fileIdentity(info os.FileInfo, dev, ino uint64, sec, nsec int64) string {
	sum := sha256.Sum256(fmt.Appendf(nil, "%d:%d:%d:%d:%d:%d:%s", dev, ino, info.Size(), info.ModTime().UnixNano(), sec, nsec, info.Name()))
	return hex.EncodeToString(sum[:])
}
