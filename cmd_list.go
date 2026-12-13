//
//  cmd_list.go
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
	"fmt"
	"strconv"

	"github.com/p2k/ropa/v2/grf"
)

// flagLetters names the bits of a file entry's flags, lowest bit first. Bits
// without a known meaning are shown by their number.
const flagLetters = "fmd34567"

// flagString renders a file entry's flags like the mode column of "ls -l":
// one character per bit, a dash where the bit is not set.
func flagString(flags uint8) string {
	b := []byte("--------")
	for i := range b {
		if flags&(1<<i) != 0 {
			b[i] = flagLetters[i]
		}
	}
	return string(b)
}

func runList(grfFilePath string, long, koreanFilenames bool) bool {
	ar, err := grf.Open(grfFilePath, grf.KoreanFilenames(koreanFilenames))
	if err != nil {
		fmt.Println("Error while opening GRF file:", err)
		return false
	}
	defer ar.Close()

	names := ar.AllFileNames()
	if !long {
		for _, name := range names {
			h := ar.Head(name)
			if h != nil && h.Linkname != "" {
				fmt.Println(name, "->", h.Linkname)
			} else {
				fmt.Println(name)
			}
		}
		return true
	}

	type entry struct {
		name string
		h    *grf.FileHeader
	}
	entries := make([]entry, 0, len(names))
	var offsetWidth, compressedWidth, sizeWidth int
	for _, name := range names {
		h := ar.Head(name)
		if h == nil {
			continue
		}
		entries = append(entries, entry{name, h})
		offsetWidth = max(offsetWidth, len(strconv.FormatUint(h.Offset, 10)))
		compressedWidth = max(compressedWidth, len(strconv.FormatUint(uint64(h.CompressedSize), 10)))
		sizeWidth = max(sizeWidth, len(strconv.FormatUint(uint64(h.Size), 10)))
	}
	for _, e := range entries {
		h := e.h
		fmt.Printf("%s %*d %*d %*d %s", flagString(h.Flags), offsetWidth, h.Offset, compressedWidth, h.CompressedSize, sizeWidth, h.Size, e.name)
		if h.Linkname != "" {
			fmt.Print(" -> ", h.Linkname)
		}
		fmt.Println()
	}
	return true
}
