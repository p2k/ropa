//
//  cmd_format.go
//  ropa
//
//  Created by p2k on 12.12.2026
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
	"errors"
	"fmt"
	"os"

	"github.com/p2k/ropa/grf"
)

// formatOptions holds the -wide, -narrow, -horizon and -master flags of the
// commands that can change an archive's format (optimize and recompress).
type formatOptions struct {
	wide, narrow, horizon, master bool
}

// changes tells whether any format flag is set.
func (o formatOptions) changes() bool {
	return o.wide || o.narrow || o.horizon || o.master
}

// valid prints an error and returns false for contradicting flags.
func (o formatOptions) valid() bool {
	switch {
	case o.wide && o.narrow:
		fmt.Println("Error: -wide and -narrow cannot be combined")
	case o.horizon && o.master:
		fmt.Println("Error: -horizon and -master cannot be combined")
	case o.narrow && o.horizon:
		fmt.Println("Error: the narrow format always uses the \"Master of Magic\" signature, so -horizon cannot be combined with -narrow")
	default:
		return true
	}
	return false
}

// apply changes the archive's format and signature as requested. The narrow
// format always uses the "Master of Magic" signature; otherwise the signature
// is only changed by -master or -horizon.
func (o formatOptions) apply(ar *grf.Archive) error {
	if o.wide || o.narrow {
		if err := ar.SetWide(o.wide); err != nil {
			return err
		}
	}
	switch {
	case o.narrow || o.master:
		return ar.SetMagicBytes(grf.MagicBytesMaster)
	case o.horizon:
		return ar.SetMagicBytes(grf.MagicBytesHorizon)
	}
	return nil
}

// printFormatError explains an error from formatOptions.apply.
func printFormatError(err error) {
	if errors.Is(err, grf.ErrTooLargeForNarrow) {
		fmt.Println("Error: the archive's data goes beyond 4 GiB, which the narrow (0x200) format cannot address")
	} else {
		fmt.Println("Error while changing the format:", err)
	}
}

// describeFormat names the archive's format and signature for messages.
func describeFormat(ar *grf.Archive) string {
	format := "narrow (0x200)"
	if ar.IsWide() {
		format = "wide (0x300)"
	}
	signature := fmt.Sprintf("%x", ar.MagicBytes)
	if bytes.Equal(ar.MagicBytes, grf.MagicBytesMaster) {
		signature = "\"Master of Magic\""
	} else if bytes.HasPrefix(ar.MagicBytes, grf.MagicBytesHorizon[:14]) {
		signature = "\"Event Horizon\""
	}
	return fmt.Sprintf("%s with the %s signature", format, signature)
}

// openOrCreate opens the GRF at the given path, or creates it if it doesn't
// exist (unless readonly). With wide, a new archive uses the wide format, and
// an existing one must already use it: -wide never converts. Prints errors.
func openOrCreate(path string, readonly, koreanFilenames, wide bool) *grf.Archive {
	ar, err := grf.Open(path, readonly, koreanFilenames)
	if err != nil && !readonly && os.IsNotExist(err) {
		if wide {
			ar, err = grf.CreateWide(path, koreanFilenames)
		} else {
			ar, err = grf.Create(path, koreanFilenames)
		}
	} else if err == nil && wide && !ar.IsWide() {
		ar.Close()
		fmt.Printf("Error: \"%s\" uses the narrow (0x200) format. -wide only applies to new archives; use \"ropa optimize -wide\" to convert an existing one.\n", path)
		return nil
	}
	if err != nil {
		fmt.Println("Error while opening GRF file:", err)
		return nil
	}
	return ar
}
