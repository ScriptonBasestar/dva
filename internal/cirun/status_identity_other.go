//go:build !darwin && !linux

package cirun

import "os"

// Without a reliable change time we must inspect every receipt.
func receiptIdentity(os.FileInfo) string { return "" }
