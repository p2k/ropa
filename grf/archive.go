//
//  archive.go
//  ropa
//
//  Created by p2k on 22.03.2023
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

// Package grf reads and writes GRF archives as used by the Ragnarok Online
// client.
package grf

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/p2k/ropa/zopfli"
	"hash"
	"io"
	"io/fs"
	"math"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"

	"github.com/ulikunitz/xz/lzma"
	"golang.org/x/text/encoding/charmap"
	"golang.org/x/text/encoding/korean"
	"lukechampine.com/blake3"
)

var (
	euckrEncoder  = korean.EUCKR.NewEncoder()
	euckrDecoder  = korean.EUCKR.NewDecoder()
	cp1252Encoder = charmap.Windows1252.NewEncoder()
	cp1252Decoder = charmap.Windows1252.NewDecoder()

	// ErrReadOnly is returned if an attempt is made to write to a read only archive.
	ErrReadOnly = errors.New("archive is read only")

	// ErrInvalidKeyLength is returned if the provided encryption key does not have the correct length.
	ErrInvalidKeyLength = errors.New("invalid key length")

	// ErrInvalidKey is returned if the provided encryption key is invalid.
	ErrInvalidKey = errors.New("invalid encryption key")

	// ErrTooLargeForNarrow is returned if data would end beyond 4 GiB in an
	// archive using the narrow (0x200) format, whose offsets are 32 bits wide.
	ErrTooLargeForNarrow = errors.New("archive too large for the narrow (0x200) format")

	// MagicBytesMaster is the classic signature at the start of a GRF file.
	MagicBytesMaster = append([]byte("Master of Magic"), 0)

	// MagicBytesHorizon is the signature used by some newer GRF files. Only
	// the first 14 bytes ("Event Horizon" and a null) identify it; the last two
	// vary between files and have no known meaning. ROPA writes "PA".
	MagicBytesHorizon = append([]byte("Event Horizon"), 0, 'P', 'A')
)

// magicPrefixHorizon is the part of MagicBytesHorizon that identifies it.
const magicPrefixHorizon = "Event Horizon\x00"

const (
	// LogicalStartOffset is the offset where the logical data of the GRF starts.
	LogicalStartOffset = 46

	// FileFlag describes a regular compressed file. It should be set for every FileHeader.
	FileFlag = 1
	// MixcryptFlag describes a mixcrypt encrypted file (obsolete).
	MixcryptFlag = 2
	// DESFlag describes a DES encrypted file (obsolete).
	DESFlag = 4

	// EncryptionInfoFileName is the internal name of the marker file for encryption which also holds the CRC32 of the key.
	EncryptionInfoFileName = "__encryption.info"

	// VersionNarrow is the classic GRF version 0x200 with 32-bit offsets.
	VersionNarrow = 0x200

	// VersionWide is the newer GRF version 0x300 ("wide" format) with 64-bit
	// offsets in the header and the file table.
	VersionWide = 0x300
)

func padding[T uint32 | uint64](s T) T {
	m := s & 7
	if m == 0 {
		return 0
	}
	return 8 - m
}

// FileNameEncoder encodes a unicode string to the archive's internal format.
type FileNameEncoder func(s string) ([]byte, error)

// FileNameDecoder decodes the archive's internal format to a unicode string.
type FileNameDecoder func(b []byte) (string, error)

// SaneFileNameEncoder does the right thing and converts Korean characters using
// the EUCKR code page as it is used by the original game developers.
func SaneFileNameEncoder(s string) ([]byte, error) {
	return euckrEncoder.Bytes([]byte(s))
}

// SaneFileNameDecoder does the right thing and converts Korean characters using
// the EUCKR code page as it is used by the original game developers.
func SaneFileNameDecoder(b []byte) (string, error) {
	bb, err := euckrDecoder.Bytes(b)
	if err != nil {
		return "", err
	}
	return string(bb), nil
}

// InsaneFileNameEncoder turns messed up file names magically into the EUCKR
// representation they should have.
func InsaneFileNameEncoder(s string) ([]byte, error) {
	t := []byte(s)
	var subs map[int]byte
	j := 0
	for i, c := range s {
		if c == 0x81 || c == 0x8d || c == 0x8f || c == 0x90 || c == 0x9d {
			if subs == nil {
				subs = make(map[int]byte)
			}
			subs[j] = byte(c)
			t[i+1] = 0xa0
		}
		j++
	}
	t, err := cp1252Encoder.Bytes(t)
	if err != nil {
		return nil, err
	}
	for i, c := range subs {
		t[i] = c
	}
	return t, nil
}

// InsaneFileNameDecoder takes perfectly fine file names in their EUCKR
// representation and messes them up completely for no reason.
func InsaneFileNameDecoder(b []byte) (string, error) {
	t := b
	var subs map[int]byte
	for i, c := range b {
		if c == 0x81 || c == 0x8d || c == 0x8f || c == 0x90 || c == 0x9d {
			if subs == nil {
				subs = make(map[int]byte)
				t = make([]byte, len(b))
				copy(t, b)
			}
			subs[i] = c
			t[i] = 0xa0
		}
	}
	t, err := cp1252Decoder.Bytes(t)
	if err != nil {
		return "", err
	}
	s := string(t)
	if subs != nil {
		j := 0
		for i := range s {
			if c, ok := subs[j]; ok {
				t[i+1] = c
			}
			j++
		}
		return string(t), nil
	}
	return s, nil
}

// SanitizeFileName restores the original Korean characters back from garbage.
func SanitizeFileName(s string) (string, error) {
	ks, err := InsaneFileNameEncoder(s)
	if err != nil {
		return "", err
	}
	return SaneFileNameDecoder(ks)
}

// ContamineFileName turns the original Korean characters to garbage.
func ContamineFileName(s string) (string, error) {
	ks, err := SaneFileNameEncoder(s)
	if err != nil {
		return "", err
	}
	return InsaneFileNameDecoder(ks)
}

// ArchiveError is returned to indicate problems within the GRF file.
type ArchiveError struct {
	msg string
}

func (e *ArchiveError) Error() string {
	return e.msg
}

func isZLIBHeader(header []byte) bool {
	h := binary.BigEndian.Uint16(header)
	if (header[0]&0x0f != 8) || (header[0]>>4 > 7) || (h%31 != 0) {
		return false
	}
	return true
}

func isLZMAHeader(header []byte) bool {
	_, err := lzma.PropertiesForCode(header[0])
	if err != nil {
		return false
	}
	if int(binary.LittleEndian.Uint32(header[1:])) < 0 {
		return false
	}
	return true
}

func newDecodingReader(r io.Reader, h *FileHeader, grfEncryptionKey []byte) (io.ReadCloser, error) {
	br := bufio.NewReader(r)
	header, err := br.Peek(2)
	if err != nil {
		return nil, err
	}

	// First test if LZMA is indicated
	isLZMA := false
	if header[0] == 0 {
		// Now properly test for LZMA
		header, err = br.Peek(lzma.HeaderLen - 7)
		if err == nil && isLZMAHeader(header) {
			isLZMA = true
		}
	}
	isZLIB := !isLZMA
	if !isLZMA {
		// Test if there's a zlib header
		isZLIB = isZLIBHeader(header)
	}

	// If it's neither and we have an encryption key, assume it's encrypted
	if !isLZMA && !isZLIB && grfEncryptionKey != nil {
		h.GRFEditorEncrypted = true
		br = bufio.NewReader(newGRFEditorCipher(br, nil, grfEncryptionKey, h.Size))
		// Round two: check again for LZMA
		header, err = br.Peek(1)
		if err != nil {
			return nil, err
		}
		if header[0] == 0 {
			header, err = br.Peek(lzma.HeaderLen - 7)
			if err == nil && isLZMAHeader(header) {
				isLZMA = true
			}
		}
		// On encryption error, the following code will (automatically) fail
	} else {
		h.GRFEditorEncrypted = false
	}
	h.GRFEditorEncryptionChecked = true

	if isLZMA {
		br.ReadByte() // consume the null byte
		header := make([]byte, lzma.HeaderLen)
		_, err := io.ReadFull(br, header[:lzma.HeaderLen-8])
		if err != nil {
			return nil, err
		}
		binary.LittleEndian.PutUint64(header[lzma.HeaderLen-8:], uint64(h.Size))
		lr, err := lzma.NewReader(io.MultiReader(bytes.NewBuffer(header), br))
		if err != nil {
			return nil, err
		}
		return io.NopCloser(lr), nil
	}

	return zlib.NewReader(br)
}

// FileHeaderHash represents the BLAKE3-256 hash of a file.
type FileHeaderHash [32]byte

// FileHeaderHashFromHex converts a hex string representation to a BLAKE3-256
// hash. Returns a zero hash on error.
func FileHeaderHashFromHex(s string) FileHeaderHash {
	var h FileHeaderHash
	if len(s) != hex.EncodedLen(len(h)) {
		return h
	}
	if _, err := hex.Decode(h[:], []byte(s)); err != nil {
		h.SetZero()
	}
	return h
}

// IsZero checks if all bytes of the hash are zero.
func (h *FileHeaderHash) IsZero() bool {
	// funroll loop
	return h[0] == 0 && h[1] == 0 && h[2] == 0 && h[3] == 0 &&
		h[4] == 0 && h[5] == 0 && h[6] == 0 && h[7] == 0 &&
		h[8] == 0 && h[9] == 0 && h[10] == 0 && h[11] == 0 &&
		h[12] == 0 && h[13] == 0 && h[14] == 0 && h[15] == 0 &&
		h[16] == 0 && h[17] == 0 && h[18] == 0 && h[19] == 0 &&
		h[20] == 0 && h[21] == 0 && h[22] == 0 && h[23] == 0 &&
		h[24] == 0 && h[25] == 0 && h[26] == 0 && h[27] == 0 &&
		h[28] == 0 && h[29] == 0 && h[30] == 0 && h[31] == 0
}

// SetZero sets all hash bytes to zero.
func (h *FileHeaderHash) SetZero() {
	h[0] = 0
	h[1] = 0
	h[2] = 0
	h[3] = 0
	h[4] = 0
	h[5] = 0
	h[6] = 0
	h[7] = 0
	h[8] = 0
	h[9] = 0
	h[10] = 0
	h[11] = 0
	h[12] = 0
	h[13] = 0
	h[14] = 0
	h[15] = 0
	h[16] = 0
	h[17] = 0
	h[18] = 0
	h[19] = 0
	h[20] = 0
	h[21] = 0
	h[22] = 0
	h[23] = 0
	h[24] = 0
	h[25] = 0
	h[26] = 0
	h[27] = 0
	h[28] = 0
	h[29] = 0
	h[30] = 0
	h[31] = 0
}

// SetWithHasher sets the hash's bytes using the hasher's `Sum()` method.
func (h *FileHeaderHash) SetWithHasher(hasher hash.Hash) {
	hs := h[:0]
	hh := hasher.Sum(hs)
	if &hh != &hs {
		copy(h[:], hh)
	}
}

// Hex returns a hex string representation.
func (h *FileHeaderHash) Hex() string {
	return hex.EncodeToString(h[:])
}

// FileHeader describes a file within a GRF archive.
type FileHeader struct {
	// Name is the name of the file.
	//
	// Forward slashes must be used instead of back slashes.
	Name string

	// Linkname is the name of the canonical file that shares its data with
	// this file.
	//
	// If Linkname is an empty string, the file is not a linked file. The
	// archive keeps this up to date; do not change it.
	Linkname string

	// CompressedSize is the compressed size of the file in bytes.
	//
	// Manipulating this value directly is discouraged.
	CompressedSize uint32

	// AlignedLength is the compressed size of the file including padding in bytes.
	//
	// Manipulating this value directly is discouraged.
	AlignedLength uint32

	// Size is the uncompressed size of the file in bytes.
	//
	// Manipulating this value directly is discouraged.
	Size uint32

	// Flags is a byte value containing attributes of the file.
	Flags uint8

	// Offset is the position of the compressed data relative to the GRF header in bytes.
	//
	// Manipulating this value directly is discouraged.
	Offset uint64

	// Deleted marks the file as deleted.
	Deleted bool

	// GRFEditorEncrypted indicates if the file is encrypted using GRF Editor style encryption.
	//
	// Its value is only reliable if GRFEditorEncryptionChecked is true.
	GRFEditorEncrypted bool

	// GRFEditorEncryptionChecked indicates if the encryption status has been checked.
	//
	// Manipulating this value directly is discouraged.
	GRFEditorEncryptionChecked bool

	// Hash is a BLAKE3-256 hash of the file's contents.
	Hash FileHeaderHash

	// StreamHash is a BLAKE3-256 hash of the file's raw/compressed data.
	StreamHash FileHeaderHash
}

// EndOffset calculates the file's end position including alignment
func (h *FileHeader) EndOffset() uint64 {
	return h.Offset + uint64(h.AlignedLength)
}

func (h *FileHeader) spaceBetween(other *FileHeader) uint64 {
	return other.Offset - h.Offset - uint64(h.AlignedLength)
}

// WriteTo writes the file header to the given writer.
//
// Uses the given encoder to encode the file name. The wide (0x300) format
// stores the offset in 64 instead of 32 bits. If the file is marked as
// deleted, this will return io.ErrUnexpectedEOF.
func (h *FileHeader) WriteTo(w io.Writer, e FileNameEncoder, wide bool) (int64, error) {
	if h.Deleted {
		return 0, io.ErrUnexpectedEOF
	}
	if !wide && h.Offset > math.MaxUint32 {
		return 0, ErrTooLargeForNarrow
	}
	bName := strings.Join(strings.Split(h.Name, "/"), "\\")
	kName, err := e(bName)
	if err != nil {
		return 0, fmt.Errorf("%s - %w", bName, err)
	}
	n1, err := w.Write(kName)
	if err != nil {
		return 0, err
	}
	v := make([]byte, 1+fileHeaderSize(wide))
	binary.LittleEndian.PutUint32(v[1:], h.CompressedSize)
	binary.LittleEndian.PutUint32(v[5:], h.AlignedLength)
	binary.LittleEndian.PutUint32(v[9:], h.Size)
	v[13] = h.Flags
	if wide {
		binary.LittleEndian.PutUint64(v[14:], h.Offset)
	} else {
		binary.LittleEndian.PutUint32(v[14:], uint32(h.Offset))
	}
	_, err = w.Write(v)
	if err != nil {
		return 0, err
	}
	return int64(n1 + len(v)), nil
}

// fileHeaderSize is the size of a file table entry without its name.
func fileHeaderSize(wide bool) int {
	if wide {
		return 21
	}
	return 17
}

// ReadFrom reads a file header from the given buffered reader.
//
// Uses the given decoder to decode the file name. The wide (0x300) format
// stores the offset in 64 instead of 32 bits.
func (h *FileHeader) ReadFrom(r *bufio.Reader, d FileNameDecoder, wide bool) error {
	kName, err := r.ReadBytes(0)
	if err != nil {
		return err
	}
	sName, err := d(kName[:len(kName)-1])
	if err != nil {
		return err
	}
	h.Name = strings.Join(strings.Split(sName, "\\"), "/")
	v := make([]byte, fileHeaderSize(wide))
	_, err = io.ReadFull(r, v)
	if err != nil {
		return err
	}
	h.CompressedSize = binary.LittleEndian.Uint32(v)
	h.AlignedLength = binary.LittleEndian.Uint32(v[4:])
	if h.AlignedLength < h.CompressedSize {
		return &ArchiveError{"file table corrupted"}
	}
	h.Size = binary.LittleEndian.Uint32(v[8:])
	h.Flags = v[12]
	if wide {
		h.Offset = binary.LittleEndian.Uint64(v[13:])
	} else {
		h.Offset = uint64(binary.LittleEndian.Uint32(v[13:]))
	}
	return nil
}

// Archive describes a GRF file.
type Archive struct {
	// Name of the file on disk (absolute path).
	//
	// Changing this value has no effect.
	Name string

	// KoreanFilenames indicates if the EUCKR text encoding is used for files
	// inside the GRF. If not, the Windows-1252 codepage is used.
	//
	// Changing this will likely produce errors when finalizing the archive.
	KoreanFilenames bool

	// IsReadonly reflects if the file has been opened read-only.
	//
	// Changing this value has no effect.
	IsReadonly bool

	// MagicBytes is the 16-byte signature at the start of the file, usually
	// MagicBytesMaster or MagicBytesHorizon. It is kept as read and written back
	// when the archive is finalized.
	//
	// Change it with SetMagicBytes.
	MagicBytes []byte

	// Key is the GRF key formerly used for encryption.
	//
	// By default this contains bytes with values of 1 through 14.
	Key [14]uint8

	// Seed is a random value formerly used for encryption.
	//
	// This value should always be zero. The wide format has no room for it.
	Seed uint32

	// FilesCount is the real number of files currently present in the GRF.
	FilesCount uint32

	// Version is the GRF file's version: VersionNarrow (0x200) or VersionWide
	// (0x300).
	//
	// Change it with SetWide.
	Version uint32

	// FileTableOffset is the position of the compressed file table relative to the GRF header in bytes.
	FileTableOffset uint64

	// FileTableCompressedSize is the size of the compressed file table in bytes.
	FileTableCompressedSize uint32

	// FileTableSize is the uncompressed size of the file table in bytes.
	FileTableSize uint32

	// AllowHybridFolderEntries influences how Open and OpenRaw treat entries that are both folders and files.
	//
	// This is mainly for WebDAV support.
	AllowHybridFolderEntries bool

	// GRFEditorEncryptionEnabled indicates whether GRF Editor style encryption is enabled.
	//
	// It will affect the next Put operation. This has no effect unless a GRF Editor key has been set.
	GRFEditorEncryptionEnabled bool

	entriesInSequence []*FileHeader
	entriesByName     map[string]*FileHeader
	folders           map[string]map[string]bool
	linkGroups        map[uint64][]*FileHeader // offset -> members, see links.go

	wfile        *os.File
	rfile        io.ReadSeekCloser
	hasChanges   bool
	insertOffset uint64
	m            sync.RWMutex
	lf           *ArchivedFile // last used archived file

	// Size of the fields before the compressed file table as it is on disk:
	// 8 (sizes) or 12 (zero word and sizes, wide format)
	fileTableFieldsSize uint32

	grfEditorKey []byte
}

// Create creates and opens a new GRF file at the given path.
//
// The archive uses the classic narrow (0x200) format with MagicBytesMaster.
// The second parameter controls whether you want to use Korean filenames or
// (mangled) filenames using the Windows-1252 codepage.
func Create(name string, koreanFilenames bool) (*Archive, error) {
	return create(name, koreanFilenames, VersionNarrow, MagicBytesMaster)
}

// CreateWide creates and opens a new GRF file at the given path using the
// wide (0x300) format with MagicBytesHorizon.
//
// See Create for the second parameter.
func CreateWide(name string, koreanFilenames bool) (*Archive, error) {
	return create(name, koreanFilenames, VersionWide, MagicBytesHorizon)
}

func create(name string, koreanFilenames bool, version uint32, magic []byte) (*Archive, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	file, err := os.Create(name)
	if err != nil {
		return nil, err
	}
	_, err = file.Write(magic)
	if err != nil {
		file.Close()
		return nil, err
	}
	a := &Archive{
		Name:            name,
		KoreanFilenames: koreanFilenames,
		MagicBytes:      bytes.Clone(magic),
		Version:         version,
		wfile:           file,
		rfile:           file,
		hasChanges:      true,
	}
	for i := range 14 {
		a.Key[i] = uint8(i + 1)
	}
	_, err = file.Write(make([]byte, 30))
	if err != nil {
		file.Close()
		return nil, err
	}
	return a, nil
}

func (a *Archive) insertFolderEntry(name string) {
	if a.folders == nil {
		a.folders = make(map[string]map[string]bool)
	}
	var entry string
	for name != "." {
		name, entry = path.Split(name)
		if name != "" {
			name = name[:len(name)-1]
		} else {
			name = "."
		}
		folder := a.folders[name]
		if folder == nil {
			folder = make(map[string]bool)
			a.folders[name] = folder
		}
		folder[entry] = true
	}
}

func (a *Archive) deleteFolderEntry(name string) {
	if a.folders == nil {
		return
	}
	var entry string
	for name != "." {
		name, entry = path.Split(name)
		if name != "" {
			name = name[:len(name)-1]
		} else {
			name = "."
		}
		folder := a.folders[name]
		if folder != nil {
			delete(folder, entry)
			if len(folder) > 0 {
				return
			}
			delete(a.folders, name)
		}
	}
}

// Open opens an existing GRF file at the given path.
//
// The file's internal headers are read and it's put in a state, where new
// data can be written or existing data can be read. If readonly is true, all
// modifying methods will fail. The last parameter controls whether you want to
// use Korean filenames or (mangled) filenames using the Windows-1252 codepage.
func Open(name string, readonly, koreanFilenames bool) (*Archive, error) {
	name, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	fi, err := os.Stat(name)
	if err != nil {
		return nil, err
	}
	flag := os.O_RDWR
	if readonly {
		flag = os.O_RDONLY
	}
	file, err := os.OpenFile(name, flag, 0666)
	if err != nil {
		return nil, err
	}

	ar, err := OpenIO(file, fi.Size(), koreanFilenames)
	if err != nil {
		return nil, err
	}

	ar.Name = name
	if !readonly {
		ar.IsReadonly = false
		ar.wfile = file
	}

	return ar, nil
}

// OpenIO opens a GRF file via the given io interface and file size.
//
// Both the narrow (0x200) and the wide (0x300) format are supported, with
// either MagicBytesMaster or MagicBytesHorizon. Archives opened like this are
// inherently read only. Close will be called on the given interface when the
// archive is closed.
func OpenIO(file io.ReadSeekCloser, fileSize int64, koreanFilenames bool) (*Archive, error) {
	// Auto-close on failure
	success := false
	defer func() {
		if !success {
			file.Close()
		}
	}()

	// Read primary header: magic (16), key (14), file table offset (4 or 8),
	// seed (4, narrow only), file count (4) and version (4)
	v := make([]byte, LogicalStartOffset)
	_, err := io.ReadFull(file, v)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		return nil, &ArchiveError{"truncated file header"}
	} else if err != nil {
		return nil, err
	}
	if !bytes.Equal(v[:16], MagicBytesMaster) && string(v[:len(magicPrefixHorizon)]) != magicPrefixHorizon {
		return nil, &ArchiveError{"invalid file header"}
	}
	a := &Archive{
		KoreanFilenames: koreanFilenames,
		IsReadonly:      true,
		MagicBytes:      bytes.Clone(v[:16]),
		entriesByName:   make(map[string]*FileHeader),
		folders:         make(map[string]map[string]bool),
		rfile:           file,
	}
	copy(a.Key[:], v[16:30])
	a.Version = binary.LittleEndian.Uint32(v[42:])
	switch a.Version {
	case VersionNarrow:
		a.FileTableOffset = uint64(binary.LittleEndian.Uint32(v[30:]))
		a.Seed = binary.LittleEndian.Uint32(v[34:])
		a.FilesCount = binary.LittleEndian.Uint32(v[38:]) - a.Seed - 7
		a.fileTableFieldsSize = 8
	case VersionWide:
		// No seed, and the count is stored as is
		a.FileTableOffset = binary.LittleEndian.Uint64(v[30:])
		a.FilesCount = binary.LittleEndian.Uint32(v[38:])
		a.fileTableFieldsSize = 12
	default:
		return nil, &ArchiveError{"invalid version"}
	}
	tableStart := a.FileTableOffset + LogicalStartOffset
	if tableStart > math.MaxInt64-uint64(a.fileTableFieldsSize) || int64(tableStart)+int64(a.fileTableFieldsSize) > fileSize {
		return nil, &ArchiveError{"truncated file"}
	}
	a.entriesInSequence = make([]*FileHeader, int(a.FilesCount))

	// Read file table
	var d = SaneFileNameDecoder
	if !koreanFilenames {
		d = InsaneFileNameDecoder
	}
	_, err = file.Seek(int64(tableStart), io.SeekStart)
	if err != nil {
		return nil, err
	}
	_, err = io.ReadFull(file, v[:a.fileTableFieldsSize])
	if err != nil {
		return nil, err
	}
	sizes := v[a.fileTableFieldsSize-8:]
	a.FileTableCompressedSize = binary.LittleEndian.Uint32(sizes)
	if int64(tableStart)+int64(a.fileTableFieldsSize)+int64(a.FileTableCompressedSize) > fileSize {
		return nil, &ArchiveError{"truncated file"}
	}
	a.FileTableSize = binary.LittleEndian.Uint32(sizes[4:])
	r, err := zlib.NewReader(io.LimitReader(file, int64(a.FileTableCompressedSize)))
	if err != nil {
		return nil, err
	}
	br := bufio.NewReader(r)
	wide := a.IsWide()
	var highestOffset, thisOffset uint64
	for i := range a.entriesInSequence {
		h := &FileHeader{}
		err = h.ReadFrom(br, d, wide)
		if err != nil {
			r.Close()
			return nil, err
		}
		a.entriesInSequence[i] = h
		if e := a.entriesByName[h.Name]; e != nil {
			// Invalid duplicate path; delete earlier file
			a.hasChanges = true
			a.deleteFolderEntry(h.Name)
			e.Deleted = true
		}
		a.entriesByName[h.Name] = h
		a.insertFolderEntry(h.Name)
		thisOffset = h.EndOffset()
		if thisOffset > highestOffset {
			highestOffset = thisOffset
		}
	}
	_, err = br.ReadByte()
	r.Close()
	if err != io.EOF {
		return nil, &ArchiveError{"file table with trailing bytes"}
	}
	a.rebuildLinks()

	// Defuse auto-close
	success = true

	// Determine insertion spot; either highest offset or end of file table
	if highestOffset > a.FileTableOffset {
		a.insertOffset = highestOffset
	} else {
		a.insertOffset = a.FileTableOffset + uint64(a.fileTableFieldsSize+a.FileTableCompressedSize)
		pad := uint64(padding(a.FileTableCompressedSize))
		if uint64(fileSize) >= a.insertOffset+LogicalStartOffset+pad {
			// Padded file table
			a.insertOffset += pad
		}
	}
	return a, nil
}

// IsWide tells whether the archive uses the wide (0x300) format.
func (a *Archive) IsWide() bool {
	return a.Version == VersionWide
}

// SetWide changes the archive's format to wide (0x300) or narrow (0x200).
//
// The format is changed when the file table is written next, so the data stays
// where it is. The magic bytes are not changed; see SetMagicBytes. Changing to
// the narrow format fails with ErrTooLargeForNarrow if any data ends beyond
// 4 GiB. The wide format has no seed, so the seed is reset to zero.
func (a *Archive) SetWide(wide bool) error {
	if a.wfile == nil {
		return ErrReadOnly
	}

	a.m.Lock()
	defer a.m.Unlock()

	if wide == a.IsWide() {
		return nil
	}
	if wide {
		a.Version = VersionWide
		a.Seed = 0
	} else {
		if !fitsNarrow(a.dataEnd()) {
			return ErrTooLargeForNarrow
		}
		a.Version = VersionNarrow
	}
	a.hasChanges = true
	return nil
}

// SetMagicBytes changes the 16-byte signature at the start of the file, usually
// to MagicBytesMaster or MagicBytesHorizon. It is written with the file table.
func (a *Archive) SetMagicBytes(magic []byte) error {
	if a.wfile == nil {
		return ErrReadOnly
	}
	if len(magic) != 16 {
		return &ArchiveError{"magic bytes must be 16 bytes long"}
	}

	a.m.Lock()
	defer a.m.Unlock()

	if !bytes.Equal(magic, a.MagicBytes) {
		a.MagicBytes = bytes.Clone(magic)
		a.hasChanges = true
	}
	return nil
}

// dataEnd returns the end of the data of the file that ends last.
func (a *Archive) dataEnd() uint64 {
	var end uint64
	for _, h := range a.entriesInSequence {
		if e := h.EndOffset(); e > end {
			end = e
		}
	}
	return end
}

// fitsNarrow tells whether data or a file table can start at the given offset
// in the narrow format, including the padding in front of a file table.
func fitsNarrow(offset uint64) bool {
	return offset+uint64(padding(offset)) <= math.MaxUint32
}

// AllFileNames returns an array of all file names within the GRF in the order
// of appearance.
func (a *Archive) AllFileNames() []string {
	a.m.RLock()
	defer a.m.RUnlock()

	fns := make([]string, len(a.entriesInSequence))

	i := 0
	for _, h := range a.entriesInSequence {
		if !h.Deleted {
			fns[i] = h.Name
			i++
		}
	}

	return fns[:i]
}

// TotalUncompressedSize returns all file sizes added up.
//
// Deleted files and linked files are not taken into account.
func (a *Archive) TotalUncompressedSize() int64 {
	a.m.RLock()
	defer a.m.RUnlock()

	var total int64
	seenOffsets := make(map[uint64]bool)
	for _, h := range a.entriesInSequence {
		if !h.Deleted {
			if !seenOffsets[h.Offset] {
				total += int64(h.Size)
				seenOffsets[h.Offset] = true
			}
		}
	}
	return total
}

// TotalCompressedSize returns all compressed file sizes added up.
//
// Deleted files and linked files are not taken into account.
func (a *Archive) TotalCompressedSize() int64 {
	a.m.RLock()
	defer a.m.RUnlock()

	var total int64
	seenOffsets := make(map[uint64]bool)
	for _, h := range a.entriesInSequence {
		if !h.Deleted {
			if !seenOffsets[h.Offset] {
				total += int64(h.CompressedSize)
				seenOffsets[h.Offset] = true
			}
		}
	}
	return total
}

// Head returns the file header of a given file within the GRF.
//
// This might return headers of files that have previously been marked as
// deleted.
func (a *Archive) Head(name string) *FileHeader {
	a.m.RLock()
	defer a.m.RUnlock()

	if a.entriesByName != nil {
		return a.entriesByName[name]
	}
	return nil
}

// RawPut inserts or replaces a file in the GRF directly.
//
// The given data stream needs to already be compressed and/or encrypted
// correctly. Will calculate the stream hash only.
func (a *Archive) RawPut(name string, r io.Reader, uncompressedSize uint32, flags uint8) (*FileHeader, error) {
	if a.wfile == nil {
		return nil, ErrReadOnly
	}

	a.m.Lock()
	defer a.m.Unlock()

	streamHasher := blake3.New(32, nil)
	ttr := &testingTeeReaderWriter{r: r, w: streamHasher}
	err := a.preparePut(name)
	if err != nil {
		return nil, err
	}
	_, err = io.Copy(a.wfile, ttr)
	if err != nil {
		return nil, err
	}
	h, err := a.finalizePut(name, uncompressedSize, flags)
	if err != nil {
		return nil, err
	}
	if h.Flags&FileFlag != 0 {
		h.GRFEditorEncrypted = ttr.IsMaybeEncrypted()
	}
	h.GRFEditorEncryptionChecked = true
	h.Hash.SetZero()
	h.StreamHash.SetWithHasher(streamHasher)
	return h, nil
}

// RawPutBytes inserts or replaces a file in the GRF directly.
//
// The given bytes need to already be compressed and/or encrypted correctly.
// Will calculate the stream hash only.
func (a *Archive) RawPutBytes(name string, data []byte, uncompressedSize uint32, flags uint8) (*FileHeader, error) {
	if a.wfile == nil {
		return nil, ErrReadOnly
	}

	a.m.Lock()
	defer a.m.Unlock()

	streamHasher := blake3.New(32, nil)
	ttw := &testingTeeReaderWriter{w: streamHasher}
	err := a.preparePut(name)
	if err != nil {
		return nil, err
	}
	_, err = ttw.Write(data)
	if err != nil {
		return nil, err
	}
	_, err = a.wfile.Write(data)
	if err != nil {
		return nil, err
	}
	h, err := a.finalizePut(name, uncompressedSize, flags)
	if err != nil {
		return nil, err
	}
	if h.Flags&FileFlag != 0 {
		h.GRFEditorEncrypted = ttw.IsMaybeEncrypted()
	}
	h.GRFEditorEncryptionChecked = true
	h.Hash.SetZero()
	h.StreamHash.SetWithHasher(streamHasher)
	return h, nil
}

// Put inserts or replaces a file in the GRF.
//
// If the file already exists, its original data will remain in the GRF but
// becomes inaccessible (if no other header points to it). The returned header
// can be used to set flags or create hard links. The last parameter can be
// used to set the compression level. Values > 9 will use Zopfli compression
// with the given number of iterations; 15 is the recommended default for this.
//
// If compression is enabled and a GRF Editor encryption key is present and
// encryption is enabled, the data will be encrypted accordingly. This can
// happen in a second pass, because the uncompressed file size needs to be known
// beforehand.
func (a *Archive) Put(name string, r io.Reader, compress int) (*FileHeader, error) {
	if a.wfile == nil {
		return nil, ErrReadOnly
	}

	a.m.Lock()
	defer a.m.Unlock()

	encrypt := a.shouldEncrypt(name, compress)

	hasher := blake3.New(32, nil)
	streamHasher := blake3.New(32, nil)
	err := a.preparePut(name)
	if err != nil {
		return nil, err
	}
	start := int64(a.insertOffset) + LogicalStartOffset
	tr := io.TeeReader(r, hasher)
	var s int64
	var flags uint8
	if compress == 0 {
		// Stored as is, so the stream is the content
		streamHasher = hasher
		s, err = io.Copy(a.wfile, tr)
		if err != nil {
			return nil, err
		}
	} else if compress < 10 {
		flags = FileFlag
		var out io.Writer = a.wfile
		if !encrypt {
			out = io.MultiWriter(a.wfile, streamHasher)
		}
		w, err := zlib.NewWriterLevel(out, compress)
		if err != nil {
			return nil, err
		}
		s, err = io.Copy(w, tr)
		if err != nil {
			return nil, err
		}
		err = w.Close()
		if err != nil {
			return nil, err
		}
		if encrypt {
			// The cipher depends on the uncompressed size, which is only known
			// now, so encrypt the written stream in place
			end, err := a.wfile.Seek(0, io.SeekCurrent)
			if err != nil {
				return nil, err
			}
			c := newGRFEditorCipher(nil, nil, a.grfEditorKey, uint32(s))
			err = c.encipherInFile(a.wfile, streamHasher, start, end-start)
			if err != nil {
				return nil, err
			}
		}
	} else {
		flags = FileFlag
		buf := &bytes.Buffer{}
		s, err = io.Copy(buf, tr)
		if err != nil {
			return nil, err
		}
		b := zopfli.Zlib(buf.Bytes(), compress, nil)
		if encrypt {
			newGRFEditorCipher(nil, nil, a.grfEditorKey, uint32(s)).encipherBlock(b)
		}
		streamHasher.Write(b) // never fails
		_, err = a.wfile.Write(b)
		if err != nil {
			return nil, err
		}
	}
	h, err := a.finalizePut(name, uint32(s), flags)
	if err != nil {
		return nil, err
	}
	h.GRFEditorEncrypted = encrypt
	h.GRFEditorEncryptionChecked = true
	h.Hash.SetWithHasher(hasher)
	h.StreamHash.SetWithHasher(streamHasher)
	return h, nil
}

// PutBytes inserts or replaces a file in the GRF using a byte array.
//
// If compression is enabled and a GRF Editor encryption key is present and
// encryption is enabled, the data will be encrypted accordingly.
func (a *Archive) PutBytes(name string, p []byte, compress int) (*FileHeader, error) {
	if a.wfile == nil {
		return nil, ErrReadOnly
	}

	a.m.Lock()
	defer a.m.Unlock()

	encrypt := a.shouldEncrypt(name, compress)

	err := a.preparePut(name)
	if err != nil {
		return nil, err
	}

	s := uint32(len(p))
	b := p
	var flags uint8
	if compress != 0 {
		flags = FileFlag
		if compress < 10 {
			buf := &bytes.Buffer{}
			w, err := zlib.NewWriterLevel(buf, compress)
			if err != nil {
				return nil, err
			}
			_, err = w.Write(p)
			if err != nil {
				return nil, err
			}
			err = w.Close()
			if err != nil {
				return nil, err
			}
			b = buf.Bytes()
		} else {
			b = zopfli.Zlib(p, compress, nil)
		}
		if encrypt {
			newGRFEditorCipher(nil, nil, a.grfEditorKey, s).encipherBlock(b)
		}
	}
	_, err = a.wfile.Write(b)
	if err != nil {
		return nil, err
	}
	h, err := a.finalizePut(name, s, flags)
	if err != nil {
		return nil, err
	}
	h.GRFEditorEncrypted = encrypt
	h.GRFEditorEncryptionChecked = true
	h.Hash.SetWithHasher(hashOf(p))
	h.StreamHash.SetWithHasher(hashOf(b))
	return h, nil
}

// hashOf returns a BLAKE3-256 hasher that has been fed with p.
func hashOf(p []byte) hash.Hash {
	h := blake3.New(32, nil)
	h.Write(p) // never fails
	return h
}

func (a *Archive) preparePut(name string) error {
	if name == "." || (a.folders != nil && a.folders[name] != nil) {
		return &ArchiveError{"cannot write to a directory entry"}
	}
	if a.lf != nil {
		a.lf = nil
	}
	_, err := a.wfile.Seek(int64(a.insertOffset)+LogicalStartOffset, io.SeekStart)
	if err != nil {
		return err
	}
	padInsert := padding(a.insertOffset)
	if padInsert > 0 {
		_, err = a.wfile.Write(make([]byte, padInsert))
		if err != nil {
			return err
		}
		a.insertOffset += padInsert
	}
	return nil
}

func (a *Archive) finalizePut(name string, uncompressedSize uint32, flags uint8) (*FileHeader, error) {
	realEnd, err := a.wfile.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, err
	}
	cs := uint32(realEnd - int64(a.insertOffset) - LogicalStartOffset)
	pad := padding(cs)
	if !a.IsWide() && !fitsNarrow(a.insertOffset+uint64(cs+pad)) {
		// The data written is beyond the file table and gets truncated
		return nil, ErrTooLargeForNarrow
	}
	if pad > 0 {
		_, err = a.wfile.Write(make([]byte, pad))
		if err != nil {
			return nil, err
		}
	}
	if a.entriesByName == nil {
		a.entriesByName = make(map[string]*FileHeader)
	}
	header := a.entriesByName[name]
	if header == nil {
		header = &FileHeader{
			Name:           name,
			CompressedSize: cs,
			AlignedLength:  cs + pad,
			Size:           uncompressedSize,
			Flags:          flags,
			Offset:         a.insertOffset,
		}
		a.entriesInSequence = append(a.entriesInSequence, header)
		a.entriesByName[name] = header
		a.insertFolderEntry(name)
		a.FilesCount++
	} else {
		if header.Deleted {
			header.Deleted = false
			a.insertFolderEntry(name)
			a.FilesCount++
		} else {
			// Copy-on-write: other members of the link group keep the old data
			a.leaveLinkGroup(header)
		}
		header.CompressedSize = cs
		header.AlignedLength = cs + pad
		header.Size = uncompressedSize
		header.Flags = flags
		header.Offset = a.insertOffset
		header.Hash.SetZero()
		header.StreamHash.SetZero()
	}
	a.insertOffset += uint64(header.AlignedLength)
	a.hasChanges = true
	return header, nil
}

// Link creates a hard link to the given file.
//
// The new entry shares the data of linkname. Does nothing if names are equal.
// An existing file at name is replaced. Returns fs.ErrNotExist if linkname does
// not exist.
func (a *Archive) Link(name string, linkname string) (*FileHeader, error) {
	if a.wfile == nil {
		return nil, ErrReadOnly
	}

	a.m.RLock()
	h := a.entriesByName[linkname]
	a.m.RUnlock()
	if h == nil || h.Deleted {
		return nil, fs.ErrNotExist
	}
	return a.LinkHeader(name, h), nil
}

// LinkHeader creates a hard link to the given file header.
//
// The new entry shares the data of the given header, which may itself be a
// link. Does nothing if name is equal to the name of the given file header. An
// existing file at name is replaced. Returns nil if the archive is read only
// or the given header has been deleted.
func (a *Archive) LinkHeader(name string, header *FileHeader) *FileHeader {
	if a.wfile == nil {
		return nil
	}

	if name == header.Name {
		return header
	}

	a.m.Lock()
	defer a.m.Unlock()

	if header.Deleted {
		return nil
	}

	if a.entriesByName == nil {
		a.entriesByName = make(map[string]*FileHeader)
	}
	link := a.entriesByName[name]
	if link == nil {
		link = &FileHeader{Name: name}
		a.entriesInSequence = append(a.entriesInSequence, link)
		a.entriesByName[name] = link
		a.insertFolderEntry(name)
		a.FilesCount++
	} else if link.Deleted {
		link.Deleted = false
		a.insertFolderEntry(name)
		a.FilesCount++
	} else {
		a.leaveLinkGroup(link)
	}
	link.CompressedSize = header.CompressedSize
	link.AlignedLength = header.AlignedLength
	link.Size = header.Size
	link.Flags = header.Flags
	link.Offset = header.Offset
	link.GRFEditorEncrypted = header.GRFEditorEncrypted
	link.GRFEditorEncryptionChecked = header.GRFEditorEncryptionChecked
	link.Hash = header.Hash
	link.StreamHash = header.StreamHash
	a.joinLinkGroup(link, header)

	a.hasChanges = true
	return link
}

// RawGet reads a raw stream from the GRF in one go.
//
// Returns the total number of bytes read and will also update the file's header
// to include its stream hash.
func (a *Archive) RawGet(name string, w io.Writer) (int64, error) {
	a.m.Lock()
	defer a.m.Unlock()

	if a.entriesByName == nil {
		return 0, fs.ErrNotExist
	}
	h := a.entriesByName[name]
	if h == nil || h.Deleted {
		return 0, fs.ErrNotExist
	}

	if a.lf != nil {
		a.lf = nil
	}

	_, err := a.rfile.Seek(int64(h.Offset)+LogicalStartOffset, io.SeekStart)
	if err != nil {
		return 0, err
	}
	var streamHasher hash.Hash
	lr := io.LimitReader(a.rfile, int64(h.CompressedSize))
	ttrw := &testingTeeReaderWriter{r: lr, w: w}
	var s int64
	if h.StreamHash.IsZero() {
		streamHasher = blake3.New(32, nil)
		ttrw.w = streamHasher
		s, err = io.Copy(w, ttrw)
	} else {
		s, err = io.Copy(ttrw, lr)
	}
	if err != nil {
		return 0, err
	}
	if h.Flags&FileFlag != 0 {
		h.GRFEditorEncrypted = ttrw.IsMaybeEncrypted()
	} else {
		h.GRFEditorEncrypted = false
	}
	h.GRFEditorEncryptionChecked = true
	if streamHasher != nil {
		h.StreamHash.SetWithHasher(streamHasher)
	}
	return s, nil
}

// Get reads a file from the GRF in one go.
//
// Returns the total number of bytes read and will also update the file's header
// to include its hash and stream hash.
func (a *Archive) Get(name string, w io.Writer) (int64, error) {
	a.m.Lock()
	defer a.m.Unlock()

	if a.entriesByName == nil {
		return 0, fs.ErrNotExist
	}
	h := a.entriesByName[name]
	if h == nil || h.Deleted {
		return 0, fs.ErrNotExist
	}

	if a.lf != nil {
		a.lf = nil
	}

	_, err := a.rfile.Seek(int64(h.Offset)+LogicalStartOffset, io.SeekStart)
	if err != nil {
		return 0, err
	}
	var hasher hash.Hash
	var streamHasher hash.Hash
	if h.Hash.IsZero() {
		hasher = blake3.New(32, nil)
	}
	var lr io.Reader
	if h.Flags&(MixcryptFlag|DESFlag) != 0 {
		lr = newGRFCryptReader(io.LimitReader(a.rfile, int64(h.AlignedLength)), h.Flags&MixcryptFlag != 0, h.CompressedSize)
	} else {
		lr = io.LimitReader(a.rfile, int64(h.CompressedSize))
	}
	if h.StreamHash.IsZero() {
		streamHasher = blake3.New(32, nil)
		lr = io.TeeReader(lr, streamHasher)
	}
	var zr io.ReadCloser
	if h.Flags&FileFlag != 0 {
		zr, err = newDecodingReader(lr, h, a.grfEditorKey)
		if err != nil {
			return 0, err
		}
	} else {
		zr = io.NopCloser(lr)
		if streamHasher != nil {
			hasher = streamHasher
		}
		h.GRFEditorEncrypted = false
		h.GRFEditorEncryptionChecked = true
	}
	var r io.Reader
	if hasher != nil && hasher != streamHasher {
		r = io.TeeReader(zr, hasher)
	} else {
		r = zr
	}
	s, err := io.Copy(w, r)
	zr.Close()
	if err != nil {
		return 0, err
	}
	if hasher != nil {
		h.Hash.SetWithHasher(hasher)
	}
	if streamHasher != nil {
		h.StreamHash.SetWithHasher(streamHasher)
	}
	if s != int64(h.Size) {
		return 0, &ArchiveError{"uncompressed size mismatch"}
	}
	return s, nil
}

func (a *Archive) doRename(oldname, newname string) bool {
	if oldname == newname {
		return true
	}

	oldh := a.entriesByName[oldname]

	if a.folders != nil {
		if f := a.folders[oldname]; f != nil && (a.AllowHybridFolderEntries || oldh == nil) {
			if len(f) > 0 {
				for entry := range f {
					a.doRename(path.Join(oldname, entry), path.Join(newname, entry))
				}
			} else {
				a.insertFolderEntry(newname)
				a.folders[newname] = make(map[string]bool)
			}
			olddir, oldbase := path.Split(oldname)
			if olddir != "" {
				olddir = olddir[:len(olddir)-1]
			} else {
				olddir = "."
			}
			delete(a.folders[olddir], oldbase)
			delete(a.folders, oldname)
			return true
		}
	}

	if oldh == nil || oldh.Deleted {
		return false
	}

	delete(a.entriesByName, oldname)
	newh := a.entriesByName[newname]
	if newh != nil && !newh.Deleted {
		newh.Deleted = true
		a.FilesCount--
		a.leaveLinkGroup(newh)
	}

	oldh.Name = newname
	a.entriesByName[newname] = oldh
	a.renameInLinkGroup(oldh)

	// Fix folder entry
	olddir, oldbase := path.Split(oldname)
	if olddir != "" {
		olddir = olddir[:len(olddir)-1]
	} else {
		olddir = "."
	}
	a.insertFolderEntry(newname)
	delete(a.folders[olddir], oldbase)

	a.hasChanges = true
	return true
}

// Rename renames (moves) oldname to newname in the GRF.
//
// An existing file at newname is replaced. If oldname is a folder, all files
// within are moved recursively. Returns false if the archive is read only or
// oldname does not exist.
func (a *Archive) Rename(oldname, newname string) bool {
	if a.wfile == nil {
		return false
	}

	// Early check
	if oldname == newname {
		return true
	}

	a.m.Lock()
	defer a.m.Unlock()

	return a.doRename(oldname, newname)
}

// Delete removes a file from the GRF.
//
// The file is not physically removed, just its file header won't be written on
// closing. Files linked to it keep their data. Returns false if the archive is
// read only or the file does not exist.
func (a *Archive) Delete(name string) bool {
	if a.wfile == nil {
		return false
	}

	a.m.Lock()
	defer a.m.Unlock()

	if a.entriesByName == nil {
		return false
	}
	h := a.entriesByName[name]
	if h == nil || h.Deleted {
		return false
	}
	h.Deleted = true
	a.FilesCount--
	a.hasChanges = true
	a.leaveLinkGroup(h)

	if a.folders != nil {
		dir, name := path.Split(name)
		if dir != "" {
			dir = dir[:len(dir)-1]
		} else {
			dir = "."
		}
		if f := a.folders[dir]; f != nil {
			delete(f, name)
		}
	}
	return true
}

func (a *Archive) doRemoveAll(name string) {
	if a.entriesByName != nil {
		h := a.entriesByName[name]
		if h != nil && !h.Deleted {
			h.Deleted = true
			a.FilesCount--
			a.hasChanges = true
			a.leaveLinkGroup(h)
		}
	}

	if a.folders != nil {
		for entry := range a.folders[name] {
			a.doRemoveAll(path.Join(name, entry))
		}
		delete(a.folders, name)

		dir, name := path.Split(name)
		if dir != "" {
			dir = dir[:len(dir)-1]
		} else {
			dir = "."
		}
		delete(a.folders[dir], name)
	}
}

// RemoveAll removes the file or folder (and its contents recursively) from the GRF.
func (a *Archive) RemoveAll(name string) error {
	a.m.Lock()
	defer a.m.Unlock()

	a.doRemoveAll(name)
	return nil
}

// writeFileTableAndHeader at the insert point and advance the insert point
// including a padding.
//
// The file table is always written behind the data, so the format (Version)
// and the magic bytes can change here without moving any data.
func (a *Archive) writeFileTableAndHeader(truncate bool) error {
	if len(a.MagicBytes) != 16 {
		return &ArchiveError{"magic bytes must be 16 bytes long"}
	}
	wide := a.IsWide()
	if !wide && a.Version != VersionNarrow {
		return &ArchiveError{"invalid version"}
	}

	if truncate {
		// In truncate mode, we place the header behind the last file
		a.insertOffset = a.dataEnd()
	}
	if !wide && !fitsNarrow(a.insertOffset) {
		return ErrTooLargeForNarrow
	}

	_, err := a.wfile.Seek(int64(a.insertOffset)+LogicalStartOffset, io.SeekStart)
	if err != nil {
		return err
	}
	padInsert := padding(a.insertOffset)
	if padInsert > 0 {
		_, err = a.wfile.Write(make([]byte, padInsert))
		if err != nil {
			return err
		}
		a.insertOffset += padInsert
	}
	a.FileTableOffset = a.insertOffset
	var fieldsSize uint32 = 8 // compressed and uncompressed size
	if wide {
		fieldsSize = 12 // preceded by a zero word
	}
	v := make([]byte, LogicalStartOffset)
	_, err = a.wfile.Write(v[:fieldsSize]) // Writes zeroes
	if err != nil {
		return err
	}
	w, err := zlib.NewWriterLevel(a.wfile, 9)
	if err != nil {
		return err
	}
	// Re-count
	a.FilesCount = 0
	a.FileTableSize = 0
	e := SaneFileNameEncoder
	if !a.KoreanFilenames {
		e = InsaneFileNameEncoder
	}
	var entrySize int64
	for _, h := range a.entriesInSequence {
		entrySize, err = h.WriteTo(w, e, wide)
		if err != io.ErrUnexpectedEOF {
			if err != nil {
				return err
			}
			a.FileTableSize += uint32(entrySize)
			a.FilesCount++
		}
	}
	err = w.Close()
	if err != nil {
		return err
	}
	fileTableRealEnd, err := a.wfile.Seek(0, io.SeekCurrent)
	if err != nil {
		return err
	}
	a.FileTableCompressedSize = uint32(fileTableRealEnd - int64(a.insertOffset) - LogicalStartOffset - int64(fieldsSize))
	pad := padding(a.FileTableCompressedSize)
	if pad > 0 {
		_, err = a.wfile.Write(v[:pad])
		if err != nil {
			return err
		}
	}
	if truncate {
		err = a.wfile.Truncate(fileTableRealEnd) // Truncate here
		if err != nil {
			return err
		}
	}

	binary.LittleEndian.PutUint32(v[fieldsSize-8:], a.FileTableCompressedSize)
	binary.LittleEndian.PutUint32(v[fieldsSize-4:], a.FileTableSize)
	_, err = a.wfile.WriteAt(v[:fieldsSize], int64(a.FileTableOffset)+LogicalStartOffset)
	if err != nil {
		return err
	}
	a.fileTableFieldsSize = fieldsSize

	// Write the whole header at once, so it never mixes old and new formats
	copy(v, a.MagicBytes)
	copy(v[16:], a.Key[:])
	if wide {
		binary.LittleEndian.PutUint64(v[30:], a.FileTableOffset)
		binary.LittleEndian.PutUint32(v[38:], a.FilesCount)
	} else {
		binary.LittleEndian.PutUint32(v[30:], uint32(a.FileTableOffset))
		binary.LittleEndian.PutUint32(v[34:], a.Seed)
		binary.LittleEndian.PutUint32(v[38:], a.FilesCount+a.Seed+7)
	}
	binary.LittleEndian.PutUint32(v[42:], a.Version)
	_, err = a.wfile.WriteAt(v, 0)
	if err != nil {
		return err
	}
	a.insertOffset += uint64(fieldsSize + a.FileTableCompressedSize + pad)
	a.hasChanges = false
	return nil
}

// Close finalizes a GRF file.
//
// This will write the file table as well as all header fields if the file has
// been modified since opening (and isn't read only).
func (a *Archive) Close() error {
	a.m.Lock()
	defer a.m.Unlock()

	if !a.hasChanges || a.wfile == nil {
		return a.rfile.Close()
	}

	err := a.writeFileTableAndHeader(true)
	if err != nil {
		return err
	}

	return a.wfile.Close()
}
