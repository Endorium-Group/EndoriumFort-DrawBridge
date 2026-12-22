package main

import (
	"bytes"
	"fmt"
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const credentialDPAPIPrefix = "ENDORIUMFORT-DPAPI-v1\n"

func validateCredentialFile(info os.FileInfo) error {
	if !info.Mode().IsRegular() {
		return fmt.Errorf("fichier token non régulier")
	}
	// Windows mode bits do not describe ACLs. Confidentiality is provided by
	// current-user DPAPI, including when the file inherits readable permissions.
	return nil
}

func protectCredential(data []byte) ([]byte, error) {
	encrypted, err := cryptCredential(data, true)
	if err != nil {
		return nil, fmt.Errorf("protection DPAPI du token : %w", err)
	}
	return append([]byte(credentialDPAPIPrefix), encrypted...), nil
}

func unprotectCredential(data []byte) ([]byte, error) {
	if !bytes.HasPrefix(data, []byte(credentialDPAPIPrefix)) {
		return nil, fmt.Errorf("token Windows ancien ou non protégé : reconnectez-vous avec login --server")
	}
	decrypted, err := cryptCredential(data[len(credentialDPAPIPrefix):], false)
	if err != nil {
		return nil, fmt.Errorf("token DPAPI illisible : reconnectez-vous avec login --server : %w", err)
	}
	return decrypted, nil
}

func cryptCredential(data []byte, protect bool) ([]byte, error) {
	if len(data) == 0 || uint64(len(data)) > uint64(^uint32(0)) {
		return nil, fmt.Errorf("taille de données DPAPI invalide")
	}
	input := windows.DataBlob{Size: uint32(len(data)), Data: &data[0]}
	var output windows.DataBlob
	var err error
	// Never use CRYPTPROTECT_LOCAL_MACHINE: the credential belongs to this user.
	if protect {
		err = windows.CryptProtectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	} else {
		err = windows.CryptUnprotectData(&input, nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &output)
	}
	runtime.KeepAlive(data)
	if output.Data != nil {
		defer windows.LocalFree(windows.Handle(unsafe.Pointer(output.Data)))
	}
	if err != nil {
		return nil, err
	}
	if output.Data == nil || output.Size == 0 {
		return nil, fmt.Errorf("résultat DPAPI vide")
	}
	buffer := unsafe.Slice(output.Data, int(output.Size))
	defer zeroBytes(buffer)
	return append([]byte(nil), buffer...), nil
}
