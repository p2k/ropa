//
//  cmd_sign.go
//  ropa
//
//  Created by p2k on 14.12.2026
//  Copyright (c) Patrick "p2k" Schneider
//
//  Licensed under the EUPL, Version 1.2 or – as soon they will be approved by
//  the European Commission - subsequent versions of the EUPL (the "Licence");
//  You may not use this work except in compliance with the Licence.
//  You may obtain a copy of the Licence at:
//
//  https://joinup.ec.europa.eu/collection/eupl/eupl-text-eupl-12
//
//  Unless required by applicable law or agreed to in writing, software
//  distributed under the Licence is distributed on an "AS IS" basis,
//  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
//  See the Licence for the specific language governing permissions and
//  limitations under the Licence.
//

package main

import (
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

// Signatures are detached Ed25519 signatures over a file's uncompressed
// content, stored as base64 in "<name>.sig". For "<name>.gz", the signature
// goes to "<name>.sig" too, so both variants share it.

func runKeygen(keyFilePath string) bool {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		fmt.Println("Error while generating key:", err)
		return false
	}
	f, err := os.OpenFile(keyFilePath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		fmt.Println("Error while creating key file:", err)
		return false
	}
	_, err = fmt.Fprintln(f, base64.StdEncoding.EncodeToString(priv.Seed()))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		fmt.Println("Error while writing key file:", err)
		return false
	}
	fmt.Println("Public key:", base64.StdEncoding.EncodeToString(pub))
	fmt.Println("All done.")
	return true
}

func loadSigningKey(keyFilePath string) (ed25519.PrivateKey, error) {
	data, err := os.ReadFile(keyFilePath)
	if err != nil {
		return nil, err
	}
	seed, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(data)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, errors.New("not a key file written by keygen")
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// signatureTarget returns the uncompressed content of a file and where its
// signature goes.
func signatureTarget(path string) ([]byte, string, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, "", err
	}
	if base, ok := strings.CutSuffix(path, ".gz"); ok {
		gzr, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, "", err
		}
		data, err = io.ReadAll(gzr)
		if err != nil {
			return nil, "", err
		}
		return data, base + ".sig", nil
	}
	return data, path + ".sig", nil
}

func runSign(keyFilePath string, paths []string) bool {
	key, err := loadSigningKey(keyFilePath)
	if err != nil {
		fmt.Println("Error while reading key file:", err)
		return false
	}
	fmt.Println("Public key:", base64.StdEncoding.EncodeToString(key.Public().(ed25519.PublicKey)))
	for _, path := range paths {
		data, sigPath, err := signatureTarget(path)
		if err != nil {
			fmt.Printf("Error while reading %s: %v\n", path, err)
			return false
		}
		sig := base64.StdEncoding.EncodeToString(ed25519.Sign(key, data))
		if err = os.WriteFile(sigPath, []byte(sig+"\n"), 0644); err != nil {
			fmt.Printf("Error while writing %s: %v\n", sigPath, err)
			return false
		}
		fmt.Println("Signed", path, "->", sigPath)
	}
	fmt.Println("All done.")
	return true
}

func runVerifySignature(publicKey string, paths []string) bool {
	pub, err := base64.StdEncoding.DecodeString(strings.TrimSpace(publicKey))
	if err != nil || len(pub) != ed25519.PublicKeySize {
		fmt.Println("Error: invalid public key")
		return false
	}
	ok := true
	for _, path := range paths {
		data, sigPath, err := signatureTarget(path)
		if err != nil {
			fmt.Printf("%s: unreadable (%v)\n", path, err)
			ok = false
			continue
		}
		b, err := os.ReadFile(sigPath)
		if err != nil {
			fmt.Printf("%s: missing signature (%v)\n", path, err)
			ok = false
			continue
		}
		sig, err := base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
		if err != nil || !ed25519.Verify(pub, data, sig) {
			fmt.Printf("%s: invalid signature\n", path)
			ok = false
			continue
		}
		fmt.Printf("%s: ok\n", path)
	}
	if !ok {
		return false
	}
	fmt.Println("All done.")
	return true
}
