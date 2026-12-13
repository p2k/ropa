//
//  filetype.go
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
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// fileTypeHeadSize is how many bytes of a file are read to detect its type.
const fileTypeHeadSize = 512

// fileKind is a type of file that inspect can tell apart.
type fileKind string

const (
	kindACT   fileKind = "ACT animation"
	kindSPR   fileKind = "SPR sprite"
	kindPAL   fileKind = "palette"
	kindIMF   fileKind = "IMF sprite layer info"
	kindGAT   fileKind = "GAT altitude map"
	kindGND   fileKind = "GND ground"
	kindRSW   fileKind = "RSW map resource"
	kindRSM   fileKind = "RSM model"
	kindRSM2  fileKind = "RSM2 model"
	kindRSX   fileKind = "RSX model"
	kindSTR   fileKind = "STR effect"
	kindEZV   fileKind = "EZV effect"
	kindGR2   fileKind = "Granny 3D model"
	kindBMP   fileKind = "BMP image"
	kindGIF   fileKind = "GIF image"
	kindJPEG  fileKind = "JPEG image"
	kindPNG   fileKind = "PNG image"
	kindTGA   fileKind = "TGA image"
	kindWAVE  fileKind = "WAVE audio"
	kindMP3   fileKind = "MP3 audio"
	kindBink  fileKind = "Bink video"
	kindZlib  fileKind = "zlib stream"
	kindLuac  fileKind = "Lua bytecode"
	kindXML   fileKind = "XML"
	kindText  fileKind = "text"
	kindBSON  fileKind = "BSON"
	kindEmpty fileKind = "empty"
	kindData  fileKind = "data"
)

// expectedKinds maps lowercase file extensions to the kinds of content they
// may hold; the first one names what the extension suggests. Other
// extensions are not expected in a GRF.
var expectedKinds = map[string][]fileKind{
	".act":  {kindACT},
	".spr":  {kindSPR},
	".pal":  {kindPAL},
	".imf":  {kindIMF},
	".gat":  {kindGAT},
	".gnd":  {kindGND},
	".rsw":  {kindRSW},
	".rsm":  {kindRSM},
	".rsm2": {kindRSM2},
	".rsx":  {kindRSX},
	".str":  {kindSTR},
	".ezv":  {kindEZV},
	".gr2":  {kindGR2},
	".bmp":  {kindBMP},
	".gif":  {kindGIF},
	".jpg":  {kindJPEG},
	".png":  {kindPNG},
	".tga":  {kindTGA},
	".wav":  {kindWAVE},
	".mp3":  {kindMP3},
	".bik":  {kindBink},
	".lua":  {kindText, kindLuac},
	".lub":  {kindLuac, kindText},
	".txt":  {kindText},
	".csv":  {kindText},
	".scp":  {kindText},
	".xml":  {kindXML},
	".bson": {kindBSON},
}

// expectedLabels describes what an extension suggests where the first of its
// expected kinds alone would be misleading.
var expectedLabels = map[string]string{
	".lua": "Lua script or bytecode",
	".lub": "Lua bytecode or script",
}

// grannyMagic is the signature of the Granny 3D files used by the client
// (32-bit little-endian, file format version 6).
var grannyMagic = []byte{0xb8, 0x67, 0xb0, 0xca, 0xf8, 0x6d, 0xb1, 0x0f, 0x84, 0x72, 0x8c, 0x7e, 0x5e, 0x19, 0x00, 0x1e}

// detectSignature identifies files by a signature near their beginning. It
// returns the kind and a description, which may add details like a version.
//
// Short signatures are combined with further checks on the following bytes,
// so that text files starting with the same letters are not mistaken for them.
func detectSignature(head []byte, size uint32) (fileKind, string) {
	has := func(off int, sig string) bool {
		return len(head) >= off+len(sig) && string(head[off:off+len(sig)]) == sig
	}
	u32 := func(off int) uint32 {
		if len(head) < off+4 {
			return 0
		}
		return binary.LittleEndian.Uint32(head[off:])
	}
	// roVersion checks for the two version bytes of ACT and SPR files.
	roVersion := func() bool {
		return len(head) >= 4 && head[3] >= 1 && head[3] <= 2 && head[2] <= 9
	}
	// version formats the two bytes at off as major.minor.
	version := func(kind fileKind, off int, majorFirst bool) string {
		if len(head) < off+2 {
			return string(kind)
		}
		major, minor := head[off], head[off+1]
		if !majorFirst {
			major, minor = minor, major
		}
		return fmt.Sprintf("%s %d.%d", kind, major, minor)
	}

	switch {
	case has(0, "AC") && roVersion():
		return kindACT, version(kindACT, 2, false)
	case has(0, "SP") && roVersion():
		return kindSPR, version(kindSPR, 2, false)
	case has(0, "GRAT"):
		return kindGAT, version(kindGAT, 4, true)
	case has(0, "GRGN"):
		return kindGND, version(kindGND, 4, true)
	case has(0, "GRSW"):
		return kindRSW, version(kindRSW, 4, true)
	case has(0, "GRSM"):
		if len(head) > 4 && head[4] >= 2 {
			return kindRSM2, version(kindRSM2, 4, true)
		}
		return kindRSM, version(kindRSM, 4, true)
	case has(0, "GRSX"):
		return kindRSX, version(kindRSX, 4, true)
	case has(0, "STRM"):
		return kindSTR, string(kindSTR)
	case has(0, "EVFF"):
		// The version follows as text, as in "EVFF0.95".
		v := head[4:min(len(head), 12)]
		if i := bytes.IndexAny(v, "\r\n"); i >= 0 {
			v = v[:i]
		}
		if len(v) > 0 && bytes.Trim(v, "0123456789.") == nil {
			return kindEZV, fmt.Sprintf("%s %s", kindEZV, v)
		}
		return kindEZV, string(kindEZV)
	case has(0, "BM") && slices.Contains([]uint32{12, 40, 52, 56, 64, 108, 124}, u32(14)):
		return kindBMP, string(kindBMP)
	case has(0, "GIF87a"), has(0, "GIF89a"):
		return kindGIF, string(kindGIF)
	case has(0, "\xff\xd8\xff"):
		return kindJPEG, string(kindJPEG)
	case has(0, "\x89PNG\r\n\x1a\n"):
		return kindPNG, string(kindPNG)
	case has(0, "RIFF") && has(8, "WAVE"):
		return kindWAVE, string(kindWAVE)
	case has(0, "ID3"), len(head) >= 2 && head[0] == 0xff && head[1]&0xe0 == 0xe0 && head[1]&0x06 != 0:
		return kindMP3, string(kindMP3)
	case has(0, "BIK") && u32(4) == size-8:
		return kindBink, string(kindBink)
	case has(0, "KB2") && u32(4) == size-8:
		return kindBink, string(kindBink) + " 2"
	case has(0, "\x1bLua"):
		if len(head) > 4 {
			return kindLuac, fmt.Sprintf("%s (Lua %d.%d)", kindLuac, head[4]>>4, head[4]&0xf)
		}
		return kindLuac, string(kindLuac)
	case has(0, "\x78\x01"), has(0, "\x78\x9c"), has(0, "\x78\xda"):
		return kindZlib, string(kindZlib)
	}
	if bytes.HasPrefix(head, grannyMagic) {
		return kindGR2, string(kindGR2)
	}
	return "", ""
}

// detectWeak checks a file for a kind that has no signature. These checks are
// only made when the extension suggests that kind, because they would match
// too many unrelated files otherwise.
func detectWeak(kind fileKind, head []byte, size uint32) bool {
	switch kind {
	case kindPAL:
		return size == 1024
	case kindTGA:
		if len(head) < 18 {
			return false
		}
		colorMapType, imageType, depth := head[1], head[2], head[16]
		return colorMapType <= 1 &&
			(imageType >= 1 && imageType <= 3 || imageType >= 9 && imageType <= 11) &&
			(depth == 8 || depth == 15 || depth == 16 || depth == 24 || depth == 32)
	case kindIMF:
		// IMF files start with their version as a 32-bit float (1.01 so far),
		// a checksum and the highest layer index, which is small.
		if len(head) < 12 {
			return false
		}
		v := math.Float32frombits(binary.LittleEndian.Uint32(head))
		return v >= 1 && v < 2 && binary.LittleEndian.Uint32(head[8:]) < 16
	case kindBSON:
		return size >= 5 && len(head) >= 4 && binary.LittleEndian.Uint32(head) == size
	}
	return false
}

// detectText tells whether the beginning of a file looks like text and
// describes its encoding.
func detectText(head []byte) (bool, string) {
	switch {
	case bytes.HasPrefix(head, []byte{0xff, 0xfe}):
		return true, "UTF-16LE text"
	case bytes.HasPrefix(head, []byte{0xfe, 0xff}):
		return true, "UTF-16BE text"
	}
	bom := bytes.HasPrefix(head, []byte{0xef, 0xbb, 0xbf})
	if bom {
		head = head[3:]
	}
	ascii := true
	for _, c := range head {
		if c < 0x20 && c != '\t' && c != '\n' && c != '\r' && c != '\f' && c != 0x1a || c == 0x7f {
			return false, ""
		}
		if c >= 0x80 {
			ascii = false
		}
	}
	switch {
	case bom:
		return true, "UTF-8 text with BOM"
	case ascii:
		return true, "ASCII text"
	}
	// The head may end in the middle of a character.
	valid := head
	for i := 0; i < utf8.UTFMax && len(valid) > 0; i++ {
		if utf8.Valid(valid) {
			return true, "UTF-8 text"
		}
		valid = valid[:len(valid)-1]
	}
	return true, "text (legacy encoding, e.g. CP949)"
}

// isXML tells whether text starts like an XML document.
func isXML(head []byte) bool {
	head = bytes.TrimPrefix(head, []byte{0xef, 0xbb, 0xbf})
	head = bytes.TrimLeft(head, " \t\r\n")
	return len(head) >= 2 && head[0] == '<' && (head[1] == '?' || head[1] == '!' || head[1] >= 'A' && head[1] <= 'Z' || head[1] >= 'a' && head[1] <= 'z')
}

// Inspection results.
const (
	statusOK       = "ok"
	statusMismatch = "mismatch"
	statusUnknown  = "unknown"
	statusError    = "error"
)

// inspection is the result of comparing a file's content with its extension.
type inspection struct {
	status   string
	expected string
	detected string
}

// expectedLabel describes what a file's extension suggests.
func expectedLabel(name string) string {
	ext := strings.ToLower(path.Ext(name))
	expected := expectedKinds[ext]
	switch {
	case expectedLabels[ext] != "":
		return expectedLabels[ext]
	case len(expected) == 0:
		return "-"
	}
	return string(expected[0])
}

// inspectFile detects the type of a file from its first bytes and compares it
// with what its extension suggests.
func inspectFile(name string, head []byte, size uint32) inspection {
	expected := expectedKinds[strings.ToLower(path.Ext(name))]
	r := inspection{expected: expectedLabel(name)}

	var kind fileKind
	switch {
	case size == 0:
		kind, r.detected = kindEmpty, string(kindEmpty)
	default:
		kind, r.detected = detectSignature(head, size)
	}
	if kind == "" {
		for _, k := range expected {
			if detectWeak(k, head, size) {
				kind, r.detected = k, string(k)
				break
			}
		}
	}
	if kind == "" {
		if text, desc := detectText(head); text {
			kind, r.detected = kindText, desc
			if isXML(head) {
				kind, r.detected = kindXML, string(kindXML)+", "+desc
			}
		} else {
			kind, r.detected = kindData, string(kindData)
		}
	}

	switch {
	case len(expected) == 0:
		r.status = statusUnknown
	case kind == kindEmpty && expected[0] == kindText:
		r.status = statusOK
	default:
		r.status = statusMismatch
		for _, k := range expected {
			if k == kind || k == kindText && kind == kindXML {
				r.status = statusOK
				break
			}
		}
	}
	return r
}
