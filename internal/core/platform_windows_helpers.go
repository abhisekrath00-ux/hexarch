//go:build windows

package core

import "strings"

func trimSlash(s string) string      { return strings.TrimRight(strings.ReplaceAll(s, "/", "\\"), "\\") }
func equalFoldPath(a, b string) bool { return strings.EqualFold(a, b) }
