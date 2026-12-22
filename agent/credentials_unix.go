//go:build !windows

package main

import (
	"fmt"
	"os"
)

func validateCredentialFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() || info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("fichier token non régulier ou permissions trop larges (attendu 600)")
	}
	return nil
}

func protectCredential(data []byte) ([]byte, error)   { return data, nil }
func unprotectCredential(data []byte) ([]byte, error) { return data, nil }
