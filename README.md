
ROPA
====

ROPA (Ragnarök Online Package Application) is a command-line toolkit for working with **GRF archives**, the container format used by the Ragnarök Online client. It can list, inspect, extract, create, update, verify, optimize, recompress, encrypt and serve GRF files, and it can turn client data into a content-addressed *filebase* for distribution.

It is written in Go, uses Zopfli for maximum compression, and treats Korean file names properly (EUC-KR) instead of showing them as Windows-1252 garbage.

Features
--------

- **Full read/write support** for GRF version 0x200 and the newer *wide* version 0x300 with 64-bit offsets, with either the `Master of Magic` or the `Event Horizon` header (see [GRF formats](#grf-formats)). Archives are modified in place: new data is appended and the file table is rewritten when you're done. Use `optimize -defrag` to reclaim the space left by replaced files.
- **Reads every common compression variant**: zlib, uncompressed entries, LZMA (as written by LessGRF / GRFCrush) and the legacy DES/mixcrypt encrypted entries.
- **GRF Editor compatible encryption**: encrypt and decrypt archives with a GRF Editor key file.
- **Fast parallel compression** using all CPU cores, with zlib levels 0–9 or Zopfli (levels above 9).
- **Deduplication**: identical files can share one copy of their data. ROPA shows these as *links*, and a plain `SYMLINKS` text file keeps them intact when you extract and rebuild. Links work like copy-on-write copies: replacing one of the files changes only that file.
- **Integrity checking** with BLAKE3 checksums of file contents or raw streams, plus a best-effort repair mode.
- **Defragmentation and sorting** that work in place and can be interrupted safely.
- **WebDAV server**: mount a GRF as a network drive and edit it with any file manager.
- **Filebase / content store**: describe a whole client (loose files plus GRF contents) as a compact YAML manifest backed by deduplicated, pre-compressed blobs, then rebuild a GRF from it.

Installation
------------

Prebuilt binaries for Linux, Windows and macOS (amd64 and arm64; Windows amd64 only) are attached to each [release](https://github.com/p2k/ropa/releases). Unpack the archive and put `ropa` somewhere on your `PATH`. The `SHA256SUMS` file lists the checksums of all archives. Run `ropa version` to see which version you have.

The macOS binaries are not signed. If macOS refuses to run `ropa`, remove the quarantine flag once:

```bash
xattr -d com.apple.quarantine ropa
```

### Building from source

You need Go 1.23 or newer and a C compiler, because Zopfli is built with cgo. The quickest way is `go install`, which puts `ropa` into `$(go env GOPATH)/bin`:

```bash
go install github.com/p2k/ropa/v2@latest
```

To build from a clone instead:

```bash
git clone https://github.com/p2k/ropa.git
```

```bash
cd ropa && go build
```

Builds from source report the version Go derives from the git tags, such as `1.0.1` for a tagged release or a pseudo-version like `1.0.2-0.20261105120000-abcdef123456` in between.

### Using the library

The GRF format support is a separate Go package that you can use in your own programs. It needs cgo as well.

```bash
go get github.com/p2k/ropa/v2/grf
```

`Open` and `Create` take the path followed by any number of options. By default `Open` is read-only, names are decoded as Korean, and `Create` writes the narrow format:

```go
ar, err := grf.Open("data.grf", grf.Writable(true))
if err != nil {
	return err
}
defer ar.Close() // writes the file table

wide, err := grf.Create("new.grf", grf.Wide(true))
```

The other options are `KoreanFilenames(false)` for Windows-1252 names and `MagicBytes` for a custom signature. The package documentation is on [pkg.go.dev](https://pkg.go.dev/github.com/p2k/ropa/v2/grf).

Quick start
-----------

```bash
ropa list data.grf
```

```bash
ropa extract -output extracted data.grf
```

```bash
cd extracted && ropa update ../new.grf data
```

```bash
ropa optimize -dedup -sort -defrag new.grf
```

Run `ropa help` for the list of commands and `ropa <command> -h` for a command's options. Options go **before** the positional arguments.

Commands
--------

### Inspecting and extracting

| Command | What it does |
| --- | --- |
| `list [-l] <grf>` | Prints every file in the archive. Linked (deduplicated) files are shown as `name -> target`. `-l` adds columns for each file's flags, offset, compressed size and size, see below. |
| `inspect [-problems] <grf> [patterns...]` | Detects what each file really contains from its first bytes, like the Unix `file` command, and compares that with what its extension suggests. See below. |
| `extract [-output dir] <grf> [patterns...]` | Extracts everything, or only the files matching the glob patterns (folders are extracted recursively). `-raw` writes the compressed streams as they are, and `-ignore` skips files that fail to extract instead of stopping. |

`list -l` shows the flags in the style of `ls -l`, one character per bit with the lowest bit first: `f` for a regular file, `m` for mixcrypt and `d` for DES encryption (both obsolete). Bits without a known meaning appear as their number (`3` to `7`). Entries without `f` are stored uncompressed, so their compressed size equals their size; official archives use this for some PNG files. The offset is the stored one, counted from the end of the 46-byte header, and all sizes are in bytes.

`inspect` prints one line per file with a status, what the extension suggests, what was detected and the name, followed by a summary. The status is `ok`, `mismatch`, `unknown` (the extension is not one that belongs in a client GRF) or `error` (the file can't be read, for example because it's encrypted and no `-key` was given; the error follows the name). `-problems` hides the files that are `ok`. The expected extensions are those of the official client data: act, bik, bmp, bson, csv, ezv, gat, gif, gnd, gr2, imf, jpg, lua, lub, mp3, pal, png, rsm, rsm2, rsw, rsx, scp, spr, str, tga, txt, wav and xml. Editor leftovers such as `Thumbs.db`, `.sfk` peak files or `.psd` sources count as unknown. The tests only look at the beginning of each file, so use `verify` to find damaged data.

When extracting, linked files are not duplicated on disk. They are recorded in a `SYMLINKS` file in the output folder instead, one `name -> target` line per link.

### Creating and modifying

| Command | What it does |
| --- | --- |
| `update <grf> <inputs...>` | Adds or replaces files and creates the GRF if it doesn't exist yet (`-wide` creates it in the wide format). Folders are added recursively. |
| `update -delete <grf> <patterns...>` | Deletes the matching files from the archive. |
| `rename <grf> <old> <new> [<old> <new>...]` | Renames files inside the archive. |
| `recompress [-level n] [-output out.grf] <grf>` | Rewrites the whole archive with a new compression level (default 15, i.e. Zopfli). Without `-output`, the input is replaced. The output keeps the input's format unless you pass the [format options](#grf-formats). |

**Paths inside the GRF are the paths you pass, relative to the current directory.** To pack an extracted client, `cd` into the folder that contains `data/` and run `ropa update ../my.grf data`. If that folder contains a `SYMLINKS` file, its links are recreated as well.

`-compress` / `-level` take 0–9 for zlib or a value above 9 for Zopfli with that many iterations; 15 is a good default. Zopfli produces smaller files but is much slower. `-nopipeline` trades speed for lower memory use.

### Integrity

| Command | What it does |
| --- | --- |
| `checksum <grf>` | Writes a BLAKE3 checksum file (`<grf name>.b3c` in the current directory, in the same `hash  name` layout as `b3sum`). |
| `checksum -stream <grf>` | Hashes the raw compressed streams instead (`.b3s`), which is faster because nothing is decompressed. |
| `checksum -fix <grf>` | Also tries to repair damaged entries: truncated files are rewritten with what could be read, and unreadable ones are removed. |
| `verify [-checksum file] <grf>` | Checks the archive against a checksum file. Missing or extra files count as failures, and the exit code is non-zero if anything fails. |

### Optimizing

`ropa optimize` takes any combination of:

- `-dedup` links files with identical content to a single copy of the data.
- `-sort` orders the file table alphabetically.
- `-defrag` rewrites the data in order and reclaims the space left by deleted or replaced files. This runs in place, and Ctrl-C leaves a valid archive behind.
- `-wide`, `-narrow`, `-horizon` and `-master` change the [format](#grf-formats).

### Encryption

```bash
ropa encrypt -key my.grfkey data.grf
```

```bash
ropa decrypt -key my.grfkey data.grf
```

The key file is either a raw 256-byte key (a permutation of the bytes 0–255) or a 260-byte GRF Editor key file. An encrypted archive contains a small `__encryption.info` marker that stores a CRC32 of the key, so using the wrong key is detected.

Most other commands also accept `-key`, so you can read and write encrypted archives directly.

### WebDAV server

```bash
ropa serve -port 8080 data.grf
```

This serves the archive at `http://127.0.0.1:8080/` (local connections only), so you can mount it in Finder, Explorer or any WebDAV client. Writes go straight into the GRF and are compressed with `-compress` (default 9). Use `-readonly` to prevent changes. Stop the server with Ctrl-C or by requesting `http://127.0.0.1:8080/close!`; the archive is finalized on shutdown.

### Filebase and content store

A *filebase* is a YAML manifest (`ROPAFilebase/v1`, specified in [FILEBASE.md](FILEBASE.md)) that lists every file of a client with its BLAKE3 hash and size. It has two sections: `root_contents` for loose files and `grf_contents` for the contents of a GRF. Next to it lives a content folder of zlib-compressed blobs named `<hash>-<size in hex>.zl`, plus an `integrity.yml.gz` map. Identical files are stored only once, and only new blobs are written on later runs.

```bash
ropa filebase -grf data.grf -content store client.filebase.yml.gz BGM System
```

```bash
ropa assemble rebuilt.grf client.filebase.yml.gz store
```

- Positional inputs after the manifest name become `root_contents`. Folders are added recursively, and anything starting with `.` is skipped.
- `-grf` accepts a GRF file or an extracted folder. With a folder, its `SYMLINKS` file is honoured. A folder named `data` is placed under a `data/` prefix, and its `SYMLINKS` file is read from the parent folder, where `extract` puts it.
- `-whiteout file` marks the listed paths as deleted (they get an all-zero hash), and `-grfname` records a GRF name override.
- Without `-content`, only the manifest is written and no blobs are stored.
- `-norecompress` stores the compressed streams of a GRF file as blobs as they are, instead of decompressing and compressing them again. Use it on a GRF that has already been through `recompress`, to save the time. Loose files, GRF entries stored without compression and encrypted entries are still compressed with `-compress`, and it has no effect when `-grf` is a folder.
- A `.gz` suffix on the manifest name compresses it.
- `assemble` builds a GRF from the `grf_contents` section by copying the pre-compressed blobs directly, so nothing is compressed again. It always creates the output file from scratch, in the wide format with `-wide`.
- `ropa contentcheck <content dir>` re-hashes every blob and **deletes** any blob whose content doesn't match its name.

### Signatures

Launchers can require that the manifests they download are signed, so a compromised server or a man in the middle can't swap them. ROPA writes detached Ed25519 signatures:

```bash
ropa keygen release.key
```

```bash
ropa sign -key release.key index.yml client.filebase.yml.gz store/integrity.yml.gz
```

```bash
ropa checksig -pubkey <public key> index.yml client.filebase.yml.gz
```

- `keygen` writes the private key (keep it secret; it is never overwritten) and prints the public key in base64, which the launcher is built with.
- `sign` writes `<file>.sig` with the base64 signature. For `<name>.gz`, the signature covers the uncompressed content and goes to `<name>.sig`, so the plain and the compressed variant share one signature. Sign again whenever a file changes.
- `checksig` checks the signatures against a public key. It goes through all files and exits with 1 if any file is unreadable or its signature is missing or invalid.

### Other utilities

- `symsort <SYMLINKS file or folder>` sorts a `SYMLINKS` file by path.
- `beamsonly [-output beamsonly.grf] <grfs...>` builds a small GRF that replaces every `.wav` in the given archives with silence, except for the item-drop "beam" sounds (or the paths listed in `-keep`). Load it with top priority to mute the game while still hearing drops.

Korean file names
-----------------

GRF files store names in EUC-KR. Many older tools decode them as Windows-1252, which turns them into the familiar mojibake such as `À¯ÀúÀÎÅÍÆäÀÌ½º`. ROPA shows and expects the real Korean names by default. Pass `-cp1252` to list, extract or add files using the mangled names instead, for example to stay compatible with existing folders or patch lists.

GRF formats
-----------

ROPA reads and writes both versions of the GRF format:

- **Narrow (0x200)**, the classic format. Its 32-bit offsets limit an archive to 4 GiB. New archives use it by default.
- **Wide (0x300)**, used by newer clients. Offsets are 64 bits wide, so there is no practical size limit, but older tools and clients can't read it.

Independently of the version, a GRF starts with one of two signatures: `Master of Magic`, or `Event Horizon` followed by two bytes that vary between files. ROPA keeps the signature an archive already has.

- `update -wide`, `assemble -wide` and `serve -wide` create new archives in the wide format with the `Event Horizon` signature. On an existing archive, `-wide` only checks that it is already wide; it never converts.
- `optimize` converts an archive in place: `-wide` or `-narrow` change the version, `-horizon` or `-master` change the signature. Only the file table is rewritten; the data stays where it is. `-narrow` always uses `Master of Magic` and fails if the archive's data goes beyond 4 GiB.
- `recompress` takes the same four options. Without them, the output keeps the input's version and signature.

```bash
ropa optimize -wide -horizon data.grf
```

Releasing
---------

1. Move the entries under `## [Unreleased]` in [CHANGELOG.md](CHANGELOG.md) to a new `## [X.Y.Z] - YYYY-MM-DD` section, and update the comparison links at the bottom.
2. Commit, then tag and push the release:

```bash
git tag vX.Y.Z && git push origin vX.Y.Z
```

The [release workflow](.github/workflows/release.yml) checks the code, builds all binaries and publishes a GitHub release with the changelog section as release notes. It stops if CHANGELOG.md has no section for the version.

License
-------

Copyright © Patrick "p2k" Schneider. Licensed under the [EUPL v1.2](LICENSE).

ROPA is an independent project and is not affiliated with or endorsed by Gravity Co., Ltd. Ragnarok Online is a trademark of its respective owner. ROPA contains no game data.
