//
//  options.go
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

package grf

// Option configures how Open, OpenIO and Create set up an Archive. Pass any
// number of options after the required arguments; later options override
// earlier ones:
//
//	ar, err := grf.Open("data.grf", grf.Writable(true))
//	ar, err := grf.Create("new.grf", grf.Wide(true))
type Option func(*options)

// options holds the settings collected from the Option values.
type options struct {
	writable        bool
	koreanFilenames bool
	wide            bool
	magicBytes      []byte
}

// newOptions applies opts to the defaults: read-only, Korean filenames, and
// the narrow format.
func newOptions(opts []Option) options {
	o := options{koreanFilenames: true}
	for _, opt := range opts {
		opt(&o)
	}
	return o
}

// Writable controls whether Open opens the archive for writing. By default an
// archive is opened read-only, and all modifying methods fail with
// ErrReadOnly. Create always returns a writable archive, and archives opened
// with OpenIO are always read-only, so both ignore this option.
func Writable(writable bool) Option {
	return func(o *options) {
		o.writable = writable
	}
}

// KoreanFilenames controls how file names are decoded and encoded. GRF files
// store names in EUC-KR; by default they are shown as Korean. With false, they
// use the Windows-1252 codepage instead, which gives the mangled names many
// older tools use.
func KoreanFilenames(korean bool) Option {
	return func(o *options) {
		o.koreanFilenames = korean
	}
}

// Wide makes Create use the wide (0x300) format with 64-bit offsets and
// MagicBytesHorizon instead of the narrow (0x200) format with
// MagicBytesMaster. Open and OpenIO detect the format and ignore this option;
// use Archive.SetWide to convert an open archive.
func Wide(wide bool) Option {
	return func(o *options) {
		o.wide = wide
	}
}

// MagicBytes makes Create write the given 16-byte signature instead of the
// default for the chosen format. Open and OpenIO keep the signature they read
// and ignore this option; use Archive.SetMagicBytes to change it.
func MagicBytes(magic []byte) Option {
	return func(o *options) {
		o.magicBytes = magic
	}
}
