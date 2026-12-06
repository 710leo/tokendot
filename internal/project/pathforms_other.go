//go:build !windows

package project

// pathForms returns root alone: only Windows gives a folder a second, short
// name.
func pathForms(root string) []string { return []string{root} }
