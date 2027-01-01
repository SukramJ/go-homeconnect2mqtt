// SPDX-License-Identifier: MIT
// Copyright (C) 2026 The go-homeconnect2mqtt Authors.

package profile

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// Zip-bomb guards for profile archives. A real archive is tiny — per
// appliance one JSON index plus two XML files, a few hundred KiB in total
// (docs/03-profile-format.md §2) — so these caps are generous while keeping
// a crafted archive from exhausting memory when inflated.
const (
	maxEntrySize   = 16 << 20 // 16 MiB inflated, per entry
	maxArchiveSize = 64 << 20 // 64 MiB inflated, across all entries
)

// haIDPattern constrains a parsed haId to file-name-safe characters. The
// haId is a plain alphanumeric device ID (docs/03-profile-format.md §3) and
// doubles as an output file name (hc-util writes <haId>.json), so path
// separators or dot-only names mark a crafted archive.
var haIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// ValidHaID reports whether s is a plausible, file-name-safe haId. It is
// the single canonical validator: every consumer that turns an haId into a
// file name must use it so the rules cannot drift apart.
func ValidHaID(s string) bool {
	if s == "." || s == ".." {
		return false
	}
	return haIDPattern.MatchString(s)
}

// Categorized onboarding errors (docs/03-profile-format.md §7). They are
// sentinels callers can match with errors.Is.
var (
	ErrInvalidProfile        = errors.New("invalid_profile_file")
	ErrParser                = errors.New("profile_file_parser_error")
	ErrApplianceNotInProfile = errors.New("appliance_not_in_profile_file")
)

// DeviceIndex is the per-device index file from the archive
// (docs/03-profile-format.md §3).
type DeviceIndex struct {
	HaID                      string `json:"haId"`
	DeviceDescriptionFileName string `json:"deviceDescriptionFileName"`
	FeatureMappingFileName    string `json:"featureMappingFileName"`
	ConnectionType            string `json:"connectionType"`
	Key                       string `json:"key"`
	IV                        string `json:"iv"`
	Brand                     string `json:"brand"`
	Type                      string `json:"type"`
	Vib                       string `json:"vib"`
	Model                     string `json:"model"`
}

// DeviceProfile is a fully parsed appliance from the archive: its index
// fields plus the parsed description. Secret fields (PSK64/IV64) are kept
// for runtime but must never be logged or published (use Redact).
type DeviceProfile struct {
	HaID           string
	ConnectionType ConnectionType
	PSK64          string
	IV64           string
	Brand          string
	Type           string
	Vib            string
	Model          string
	Description    *Description
}

// ConnectionType is the transport mode; duplicated here (the homeconnect
// package owns the canonical type) to avoid an import cycle.
type ConnectionType string

// Connection type values.
const (
	ConnectionAES ConnectionType = "AES"
	ConnectionTLS ConnectionType = "TLS"
)

// DefaultHost returns the mDNS-resolvable default host name for the
// appliance (docs/03 §3): the haId for AES, brand-type-haId for TLS.
func (p *DeviceProfile) DefaultHost() string {
	if p.ConnectionType == ConnectionTLS {
		return fmt.Sprintf("%s-%s-%s", p.Brand, p.Type, p.HaID)
	}
	return p.HaID
}

// ParseArchiveFile reads a profile ZIP from disk and parses every device.
func ParseArchiveFile(zipPath string, logger *slog.Logger) ([]*DeviceProfile, error) {
	data, err := os.ReadFile(zipPath) //nolint:gosec // operator-supplied path
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	return ParseArchiveBytes(data, logger)
}

// ParseArchiveDir parses every *.zip in dir and aggregates the appliances.
// An unparseable archive is skipped + logged (lenient loading), not fatal, so
// one bad ZIP in the drop folder doesn't block the others. Of an appliance that
// is in several archives the one modified last counts; the others are logged.
// It errors only when the directory holds no *.zip at all.
func ParseArchiveDir(dir string, logger *slog.Logger) ([]*DeviceProfile, error) {
	if logger == nil {
		logger = slog.Default()
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	type source struct {
		file string
		at   time.Time
		pos  int // in all
	}
	var all []*DeviceProfile
	from := map[string]source{} // by haId
	var zips int
	for _, e := range entries {
		if e.IsDir() || !strings.EqualFold(filepath.Ext(e.Name()), ".zip") {
			continue
		}
		zips++
		profs, err := ParseArchiveFile(filepath.Join(dir, e.Name()), logger)
		if err != nil {
			logger.Warn("profile.skip_archive", slog.String("file", e.Name()), slog.String("err", err.Error()))
			continue
		}
		var at time.Time
		if info, err := e.Info(); err == nil {
			at = info.ModTime()
		}
		for _, p := range profs {
			src := source{file: e.Name(), at: at, pos: len(all)}
			former, twice := from[p.HaID]
			if !twice {
				all = append(all, p)
				from[p.HaID] = src
				continue
			}
			passed := src
			if !at.Before(former.at) {
				src.pos = former.pos
				all[src.pos], from[p.HaID], passed = p, src, former
			}
			logger.Warn("profile.appliance_twice",
				slog.String("haid", p.HaID),
				slog.String("used", from[p.HaID].file),
				slog.String("passed_over", passed.file),
				slog.String("note", "the archive modified last is used; remove the other one"))
		}
	}
	if zips == 0 {
		return nil, fmt.Errorf("%w: no *.zip in %s", ErrInvalidProfile, dir)
	}
	return all, nil
}

// ParseArchiveBytes parses an in-memory profile ZIP. It finds every *.json
// index, resolves the referenced XML files explicitly (not by naming
// convention, docs/03 §2) and parses each device.
func ParseArchiveBytes(data []byte, logger *slog.Logger) ([]*DeviceProfile, error) {
	if logger == nil {
		logger = slog.Default()
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidProfile, err)
	}
	// Zip-bomb guard, fast path: reject on the declared sizes before
	// inflating anything. The read loop below re-checks the actual bytes
	// because a crafted header can under-declare.
	var declared uint64
	for _, f := range zr.File {
		if f.UncompressedSize64 > maxEntrySize {
			return nil, fmt.Errorf("%w: entry %s declares %d inflated bytes (max %d)",
				ErrInvalidProfile, f.Name, f.UncompressedSize64, int64(maxEntrySize))
		}
		declared += f.UncompressedSize64 // no overflow: each addend capped above
	}
	if declared > maxArchiveSize {
		return nil, fmt.Errorf("%w: archive declares %d inflated bytes (max %d)",
			ErrInvalidProfile, declared, int64(maxArchiveSize))
	}
	files := map[string][]byte{}
	var total int64
	for _, f := range zr.File {
		rc, err := f.Open()
		if err != nil {
			return nil, fmt.Errorf("%w: open %s: %w", ErrInvalidProfile, f.Name, err)
		}
		b, err := io.ReadAll(io.LimitReader(rc, maxEntrySize+1))
		_ = rc.Close()
		if err != nil {
			return nil, fmt.Errorf("%w: read %s: %w", ErrInvalidProfile, f.Name, err)
		}
		if len(b) > maxEntrySize {
			return nil, fmt.Errorf("%w: entry %s inflates past %d bytes",
				ErrInvalidProfile, f.Name, int64(maxEntrySize))
		}
		total += int64(len(b))
		if total > maxArchiveSize {
			return nil, fmt.Errorf("%w: archive inflates past %d bytes at entry %s",
				ErrInvalidProfile, int64(maxArchiveSize), f.Name)
		}
		files[f.Name] = b
	}
	return parseFileSet(files, logger)
}

// parseFileSet builds device profiles from a name->bytes map (shared by
// the ZIP and loose-file paths).
func parseFileSet(files map[string][]byte, logger *slog.Logger) ([]*DeviceProfile, error) {
	var profiles []*DeviceProfile
	var jsonNames []string
	for name := range files {
		if strings.HasSuffix(strings.ToLower(name), ".json") {
			jsonNames = append(jsonNames, name)
		}
	}
	if len(jsonNames) == 0 {
		return nil, fmt.Errorf("%w: no .json index in archive", ErrInvalidProfile)
	}
	for _, name := range jsonNames {
		var pj DeviceIndex
		if err := json.Unmarshal(files[name], &pj); err != nil {
			return nil, fmt.Errorf("%w: %s: %w", ErrInvalidProfile, name, err)
		}
		// The haId is used verbatim as an output file name downstream, so a
		// crafted value like "../../x" would escape the target directory.
		// Lenient loading: skip this profile, keep the rest of the archive.
		if !ValidHaID(pj.HaID) {
			err := fmt.Errorf("%w: %s: haId is not file-name-safe", ErrInvalidProfile, name)
			logger.Warn("profile.skip_profile",
				slog.String("index", name), slog.String("haId", pj.HaID), slog.String("err", err.Error()))
			continue
		}
		descXML, ok := lookupFile(files, pj.DeviceDescriptionFileName, name)
		if !ok {
			return nil, fmt.Errorf("%w: missing %s", ErrInvalidProfile, pj.DeviceDescriptionFileName)
		}
		fmXML, ok := lookupFile(files, pj.FeatureMappingFileName, name)
		if !ok {
			return nil, fmt.Errorf("%w: missing %s", ErrInvalidProfile, pj.FeatureMappingFileName)
		}
		desc, err := ParseDescription(descXML, fmXML, logger)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrParser, err)
		}
		desc.HaID, desc.Vib = pj.HaID, pj.Vib
		profiles = append(profiles, &DeviceProfile{
			HaID:           pj.HaID,
			ConnectionType: ConnectionType(strings.ToUpper(pj.ConnectionType)),
			PSK64:          pj.Key,
			IV64:           pj.IV,
			Brand:          pj.Brand,
			Type:           pj.Type,
			Vib:            pj.Vib,
			Model:          pj.Model,
			Description:    desc,
		})
	}
	if len(profiles) == 0 {
		return nil, fmt.Errorf("%w: no valid profile in archive", ErrInvalidProfile)
	}
	return profiles, nil
}

// lookupFile resolves a referenced file name within the archive, trying
// the exact name, the base name and the path relative to the index file.
func lookupFile(files map[string][]byte, ref, indexName string) ([]byte, bool) {
	if ref == "" {
		return nil, false
	}
	if b, ok := files[ref]; ok {
		return b, true
	}
	base := path.Base(ref)
	if b, ok := files[base]; ok {
		return b, true
	}
	if dir := path.Dir(indexName); dir != "." {
		if b, ok := files[path.Join(dir, base)]; ok {
			return b, true
		}
	}
	// Last resort: match by base name anywhere in the archive.
	for name, b := range files {
		if path.Base(name) == base {
			return b, true
		}
	}
	return nil, false
}
