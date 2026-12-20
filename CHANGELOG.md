# Changelog

All notable changes to this project are documented in this file.

The format is based on [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and this project adheres to [Semantic Versioning](https://semver.org/spec/v2.0.0.html). The version applies to the command-line interface, to the file formats described in [FILEBASE.md](FILEBASE.md) and, from 2.0.0 on, to the API of the `grf` package.

## [Unreleased]

## [2.2.0] - 2026-12-20

### Added

- `filebase -norecompress` stores the compressed streams of a GRF as content blobs as they are, which saves the time of compressing them again when the GRF has already been through `recompress`.

### Fixed

- `contentcheck` no longer stops at the `integrity.yml.gz` in the content folder; it only checks `.zl` blobs. A blob that isn't a valid zlib stream is now deleted like any other broken blob instead of stopping the check.

## [2.1.0] - 2026-12-14

### Added

- `keygen`, `sign` and `checksig` create a signing key and write and check detached Ed25519 signatures (`<file>.sig`), for launchers that verify the manifests they download. A `.gz` file is signed over its uncompressed content.

## [2.0.0] - 2026-12-14

The command-line interface stays compatible and existing archives are unaffected. Programs using the `grf` package need to import `github.com/p2k/ropa/v2/grf` and pass options to `Open`, `OpenIO` and `Create`, as listed under Changed.

### Added

- `list -l` shows each file's flags, offset, compressed size and size in aligned columns.
- `inspect` detects what each file contains and compares it with what its extension suggests, to find misnamed or unreadable files in large archives.

### Changed

- The module path is now `github.com/p2k/ropa/v2`, as Go requires for a new major version. Install with `go install github.com/p2k/ropa/v2@latest` and import `github.com/p2k/ropa/v2/grf`.
- `grf` package: `Open`, `OpenIO` and `Create` take functional options instead of boolean parameters: `Writable`, `KoreanFilenames`, `Wide` and `MagicBytes`. `Open` is read-only unless `Writable(true)` is given, and names are Korean unless `KoreanFilenames(false)` is given. `CreateWide(name)` is replaced by `Create(name, grf.Wide(true))`.

## [1.1.0] - 2026-12-12

The `grf` package has incompatible API changes, listed under Changed. The command-line interface and existing archives are unaffected.

### Added

- Support for the wide GRF format (version 0x300) used by newer clients, which has 64-bit offsets, and for the `Event Horizon` signature. Both are read automatically, and an archive's signature is kept when it is changed.
- `-wide` for `update`, `assemble` and `serve` creates new archives in the wide format.
- `-wide`, `-narrow`, `-horizon` and `-master` for `optimize` (in place) and `recompress` change an archive's format and signature.

### Changed

- `grf` package: offsets are 64 bits wide (`FileHeader.Offset`, `Archive.FileTableOffset`, `EndOffset`), `OpenIO` takes the file size as `int64`, and `FileHeader.WriteTo` and `ReadFrom` take a parameter for the wide format. New: `CreateWide`, `IsWide`, `SetWide`, `SetMagicBytes`, `Archive.MagicBytes`, `MagicBytesMaster`, `MagicBytesHorizon` and `ErrTooLargeForNarrow`.
- Archive files larger than 4 GiB can be opened (their data must still start below 4 GiB in the narrow format).

### Fixed

- `optimize -defrag` overwrote a file that was already in the right place but lacked the usual 8-byte padding, as in archives written by other tools (including the official 0x300 ones).
- Writing more than 4 GiB of data to a narrow archive now fails with an error instead of producing a broken archive.

## [1.0.2] - 2026-11-05

If you wrote to encrypted archives with an earlier version: files added by `update` or `recompress` without `-nopipeline` were stored unencrypted but are still readable; run `ropa encrypt` on the archive to encrypt them. Files written with `-key` by `-nopipeline` or `serve`, and Zopfli-compressed files written with `-nopipeline`, are damaged and need to be added again.

### Changed

- `optimize -dedup` now also catches files that shared data with a file it had just deduplicated, which previously needed a second run.

### Fixed

- Replacing, deleting or renaming a file that other entries were linked to left those links pointing at the old name until the archive was reopened. `update` could then give a new link from `SYMLINKS` the replaced file's new data instead of the data of the file it names, and `Link` in the `grf` package crashed after the original file had been renamed.
- Files written with `PutBytes` (for example through `serve`) all got the same content hash, so deduplicating in the same session could link files with different contents.
- `serve`: a file deleted and then uploaded again under the same name was missing from folder listings until the archive was reopened.
- `optimize` had a data race between its progress display and the next step.
- Writing to an encrypted archive with `update -nopipeline`, `recompress -nopipeline` or `serve` produced corrupted files while reporting success.
- `update` and `recompress` without `-nopipeline` wrote new files unencrypted into encrypted archives.
- `update -nopipeline` and `recompress -nopipeline` with Zopfli (levels above 9) stored files as if they were uncompressed, so they could not be read back.
- The `__encryption.info` marker is never encrypted, so an archive stays openable when the marker is copied, for example by `recompress`.
- `Put` and `PutBytes` in the `grf` package recorded stream hashes of the uncompressed instead of the compressed data.

## [1.0.1] - 2026-11-05

### Changed

- The module path is now `github.com/p2k/ropa`, so ROPA can be installed with `go install github.com/p2k/ropa@latest` and the `grf` package can be imported by other projects.
- `ropa version` reports the module version when the binary was built with `go install` or from a git checkout.

## [1.0.0] - 2026-11-03

First tagged release.

### Added

- Read and write support for GRF 0x200 archives, including zlib, uncompressed, LZMA (LessGRF / GRFCrush) and legacy DES/mixcrypt entries.
- Commands: `list`, `extract`, `update` (with `-delete`), `rename`, `checksum`, `verify`, `optimize` (`-dedup`, `-sort`, `-defrag`), `recompress`, `encrypt`, `decrypt`, `serve`, `filebase`, `assemble`, `contentcheck`, `symsort`, `beamsonly` and `version`.
- Parallel compression with zlib or Zopfli.
- Deduplicated files as links, kept intact across `extract` and `update` through `SYMLINKS` files.
- BLAKE3 content and stream checksums, with a best-effort repair mode (`checksum -fix`).
- GRF Editor compatible encryption.
- WebDAV server with read and write support.
- `ROPAFilebase/v1` and `ROPAIntegrityMap/v1` formats with a deduplicated content store.
- Proper handling of Korean (EUC-KR) file names, with `-cp1252` for mangled names.

### Fixed

- `update -quiet` and `recompress -quiet` crashed after writing. `recompress` left its temporary file behind instead of replacing the original.
- `update` hung forever when a link's target was not among the inputs, and skipped writing when only links were given.
- The parallel write pipeline crashed when more than one job failed, and had a data race between finishing a job and starting the next one.
- `serve` crashed without a GRF argument.
- `filebase -grf <folder>` listed the `SYMLINKS` file as content, and missed it when given a `data` folder.
- Read errors in filebases, checksum, whiteout, integrity and `SYMLINKS` files were silently ignored, so a truncated file could be processed as if it were complete.
- Hex hashes of the wrong length were partially accepted.

[Unreleased]: https://github.com/p2k/ropa/compare/v2.2.0...HEAD
[2.2.0]: https://github.com/p2k/ropa/compare/v2.1.0...v2.2.0
[2.1.0]: https://github.com/p2k/ropa/compare/v2.0.0...v2.1.0
[2.0.0]: https://github.com/p2k/ropa/compare/v1.1.0...v2.0.0
[1.1.0]: https://github.com/p2k/ropa/compare/v1.0.2...v1.1.0
[1.0.2]: https://github.com/p2k/ropa/compare/v1.0.1...v1.0.2
[1.0.1]: https://github.com/p2k/ropa/compare/v1.0.0...v1.0.1
[1.0.0]: https://github.com/p2k/ropa/releases/tag/v1.0.0
