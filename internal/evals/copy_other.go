//go:build !darwin

package evals

import "errors"

func cloneTree(string, string) error { return errors.ErrUnsupported }
