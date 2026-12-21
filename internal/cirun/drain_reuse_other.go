//go:build !darwin && !linux

package cirun

import "context"

func plainCheckoutPath(string) bool                   { return false }
func plainCheckoutACL(context.Context, []string) bool { return false }
