//
//  cmd_inspect.go
//  ropa
//
//  Created by p2k on 13.12.2026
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
	"errors"
	"fmt"
	"io"
	"io/fs"
	"path/filepath"
	"slices"

	"github.com/p2k/ropa/v2/grf"
)

// matchFiles returns the files matching the given glob patterns. Matching
// folders include all files inside them.
func matchFiles(ar *grf.Archive, patterns []string) ([]string, error) {
	if len(patterns) == 0 {
		return ar.AllFileNames(), nil
	}
	var files []string
	for _, pattern := range patterns {
		matches, err := ar.Glob(filepath.ToSlash(pattern))
		if err != nil {
			return nil, fmt.Errorf("match pattern \"%s\": %w", pattern, err)
		}
		for _, match := range matches {
			err = fs.WalkDir(ar, match, func(path string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if !d.IsDir() {
					files = append(files, path)
				}
				return nil
			})
			if err != nil {
				return nil, err
			}
		}
	}
	slices.Sort(files)
	return slices.Compact(files), nil
}

// readHead reads up to fileTypeHeadSize bytes from the beginning of a file.
func readHead(ar *grf.Archive, name string) ([]byte, error) {
	f, err := ar.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	head := make([]byte, fileTypeHeadSize)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) && !errors.Is(err, io.EOF) {
		return nil, err
	}
	return head[:n], nil
}

func runInspect(grfFilePath, keyFilePath string, patterns []string, problemsOnly, koreanFilenames bool) bool {
	ar, err := grf.Open(grfFilePath, grf.KoreanFilenames(koreanFilenames))
	if err != nil {
		fmt.Println("Error while opening GRF file:", err)
		return false
	}
	defer ar.Close()

	if !loadSetEncryptionKeyWithFile(keyFilePath, false, ar) {
		return false
	}

	if keyFilePath == "" && ar.Head(grf.EncryptionInfoFileName) != nil {
		fmt.Println("Note: this archive is encrypted; without -key its encrypted files are unreadable.")
	}

	names, err := matchFiles(ar, patterns)
	if err != nil {
		fmt.Println("Error while listing files:", err)
		return false
	}

	type result struct {
		name string
		err  error
		inspection
	}
	results := make([]result, 0, len(names))
	counts := map[string]int{}
	var statusWidth, expectedWidth, detectedWidth int
	for _, name := range names {
		h := ar.Head(name)
		if h == nil {
			continue
		}
		var r inspection
		var readErr error
		head, err := readHead(ar, name)
		if err != nil {
			r = inspection{status: statusError, expected: expectedLabel(name), detected: "unreadable"}
			readErr = err
		} else {
			r = inspectFile(name, head, h.Size)
		}
		counts[r.status]++
		if problemsOnly && r.status == statusOK {
			continue
		}
		results = append(results, result{name, readErr, r})
		statusWidth = max(statusWidth, len(r.status))
		expectedWidth = max(expectedWidth, len(r.expected))
		detectedWidth = max(detectedWidth, len(r.detected))
	}

	for _, r := range results {
		fmt.Printf("%-*s  %-*s  %-*s  %s", statusWidth, r.status, expectedWidth, r.expected, detectedWidth, r.detected, r.name)
		if r.err != nil {
			fmt.Print(": ", r.err)
		}
		fmt.Println()
	}
	if len(results) > 0 {
		fmt.Println()
	}
	fmt.Printf("%d files: %d ok, %d mismatch, %d unknown, %d error\n",
		counts[statusOK]+counts[statusMismatch]+counts[statusUnknown]+counts[statusError],
		counts[statusOK], counts[statusMismatch], counts[statusUnknown], counts[statusError])
	return true
}
