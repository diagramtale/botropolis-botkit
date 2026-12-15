// Installing OpenCode when the machine has none the provider runs
// (BotDevTeam's docs/opencode-harness-design.md §Installing OpenCode): the pinned
// release's asset for this machine downloaded from GitHub, checked against
// its carried SHA-256 before anything of it is unpacked, and unpacked into
// `opencode/<version>/` in the provider's folder. An asset whose checksum
// differs is deleted, and nothing of it is run. the provider never changes a
// copy of OpenCode it did not install.

package opencode

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"hash"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
)

// The bounds of an install: the whole download, and the largest asset and
// program the provider takes.
const (
	installTimeout    time.Duration = 15 * time.Minute
	largestAsset      int64         = 1 << 30
	largestProgram    int64         = 2 << 30
	releaseDownloadAt string        = "https://github.com"
)

// installedFolder is the folder in the provider's folder its copies of
// OpenCode are unpacked in, one folder per version.
const installedFolder string = "opencode"

// versionFolder matches a folder holding one version the provider installed,
// such as 2.5.1, and no other of installedFolder's: a session's
// configuration folder is never taken for one.
var versionFolder *regexp.Regexp = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// Installer installs a release of OpenCode into the provider's folder.
type Installer struct {
	// Folder is the provider's folder.
	Folder string
	// Release is what is installed, PinnedRelease when its Version is
	// empty.
	Release Release
	// DownloadAt is where releases are downloaded from, GitHub when
	// empty: <DownloadAt>/anomalyco/opencode/releases/download/v<version>/<asset>.
	DownloadAt string
	// Client downloads, http.DefaultClient when nil.
	Client *http.Client
	// System and Architecture are this machine's, runtime.GOOS and
	// runtime.GOARCH when empty.
	System       string
	Architecture string
}

// ProgramIn is where the provider's copy of version of OpenCode is, in folder,
// the provider's folder, whether or not it is installed.
func ProgramIn(folder string, version string) string {
	return filepath.Join(folder, installedFolder, version, "opencode")
}

// InstalledCopies are the programs of the versions of OpenCode the provider
// installed in folder, the pinned one first, whether or not it is there
// yet, then any other there, newest first: where a caller looks for the
// program after its own search path.
func InstalledCopies(folder string) []string {
	var copies []string = []string{ProgramIn(folder, PinnedRelease.Version)}
	var others []string
	var version string
	for _, version = range installedVersions(folder) {
		if version != PinnedRelease.Version {
			others = append(others, version)
		}
	}
	sort.Sort(sort.Reverse(byVersion(others)))
	for _, version = range others {
		copies = append(copies, ProgramIn(folder, version))
	}
	return copies
}

// installedVersions are the versions installed in folder.
func installedVersions(folder string) []string {
	var entries []os.DirEntry
	entries, _ = os.ReadDir(filepath.Join(folder, installedFolder))
	var versions []string
	var entry os.DirEntry
	for _, entry = range entries {
		if entry.IsDir() && versionFolder.MatchString(entry.Name()) {
			versions = append(versions, entry.Name())
		}
	}
	return versions
}

// RemoveOtherVersions removes every version the provider installed in folder
// but keep, once keep's program is there; called at the provider's start,
// before any bot runs on one.
func RemoveOtherVersions(folder string, keep string) error {
	var err error
	_, err = os.Stat(ProgramIn(folder, keep))
	if err != nil {
		return nil
	}
	var failed []error
	var version string
	for _, version = range installedVersions(folder) {
		if version == keep {
			continue
		}
		err = os.RemoveAll(filepath.Join(folder, installedFolder, version))
		if err != nil {
			failed = append(failed, err)
		}
	}
	return errors.Join(failed...)
}

// Install downloads the release's asset for this machine, checks it and
// unpacks its program into the provider's folder, answering the program's path.
// When that version is already there, nothing is downloaded.
func (installer Installer) Install(callContext context.Context) (string, error) {
	var release Release = installer.Release
	if release.Version == "" {
		release = PinnedRelease
	}
	var program string = ProgramIn(installer.Folder, release.Version)
	var err error
	_, err = os.Stat(program)
	if err == nil {
		return program, nil
	}
	var system, architecture string = installer.System, installer.Architecture
	if system == "" {
		system = runtime.GOOS
	}
	if architecture == "" {
		architecture = runtime.GOARCH
	}
	var asset string
	asset, err = AssetName(system, architecture)
	if err != nil {
		return "", err
	}
	var checksum string = release.Checksums[asset]
	if checksum == "" {
		return "", fmt.Errorf("botkit carries no checksum for %s of OpenCode %s, so it is not installed", asset, release.Version)
	}
	var parent string = filepath.Join(installer.Folder, installedFolder)
	err = os.MkdirAll(parent, 0o700)
	if err != nil {
		return "", err
	}
	var downloaded string
	downloaded, err = installer.download(callContext, release.Version, asset, checksum, parent)
	if err != nil {
		return "", err
	}
	defer os.Remove(downloaded)
	var unpacking string
	unpacking, err = os.MkdirTemp(parent, ".unpacking-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(unpacking)
	if strings.HasSuffix(asset, ".zip") {
		err = unpackZip(downloaded, filepath.Join(unpacking, "opencode"))
	} else {
		err = unpackTarGz(downloaded, filepath.Join(unpacking, "opencode"))
	}
	if err != nil {
		return "", fmt.Errorf("unpacking %s: %w", asset, err)
	}
	err = os.Rename(unpacking, filepath.Dir(program))
	if err != nil {
		return "", err
	}
	return program, nil
}

// download writes the asset into a new file in folder, checking its
// SHA-256 as it is written: one that differs is deleted, and the error
// says so.
func (installer Installer) download(callContext context.Context, version string, asset string, checksum string,
	folder string) (string, error) {
	var cancel context.CancelFunc
	callContext, cancel = context.WithTimeout(callContext, installTimeout)
	defer cancel()
	var at string = installer.DownloadAt
	if at == "" {
		at = releaseDownloadAt
	}
	var address string = strings.TrimSuffix(at, "/") + "/" + path.Join(releaseRepository, "releases", "download", "v"+version, asset)
	var request *http.Request
	var err error
	request, err = http.NewRequestWithContext(callContext, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	var client *http.Client = installer.Client
	if client == nil {
		client = http.DefaultClient
	}
	var response *http.Response
	response, err = client.Do(request)
	if err != nil {
		return "", fmt.Errorf("downloading %s: %w", asset, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("downloading %s: GitHub answered %s", asset, response.Status)
	}
	var file *os.File
	file, err = os.CreateTemp(folder, ".download-")
	if err != nil {
		return "", err
	}
	var digest hash.Hash = sha256.New()
	var written int64
	written, err = io.Copy(io.MultiWriter(file, digest), io.LimitReader(response.Body, largestAsset+1))
	var closeError error = file.Close()
	if err == nil {
		err = closeError
	}
	if err == nil && written > largestAsset {
		err = fmt.Errorf("it is larger than %d bytes", largestAsset)
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("downloading %s: %w", asset, err)
	}
	var got string = hex.EncodeToString(digest.Sum(nil))
	if got != checksum {
		_ = os.Remove(file.Name())
		return "", fmt.Errorf("the download of %s does not match its checksum (SHA-256 %s, not %s): it is deleted, and nothing of it was run",
			asset, got, checksum)
	}
	return file.Name(), nil
}

// unpackTarGz writes the archive's `opencode`, a regular file at its top,
// to program; nothing else of it is written.
func unpackTarGz(archive string, program string) error {
	var file *os.File
	var err error
	file, err = os.Open(archive)
	if err != nil {
		return err
	}
	defer file.Close()
	var unzipped *gzip.Reader
	unzipped, err = gzip.NewReader(file)
	if err != nil {
		return err
	}
	defer unzipped.Close()
	var reader *tar.Reader = tar.NewReader(unzipped)
	for {
		var header *tar.Header
		header, err = reader.Next()
		if err == io.EOF {
			return errors.New("it holds no opencode program")
		}
		if err != nil {
			return err
		}
		if header.Typeflag == tar.TypeReg && path.Clean(header.Name) == "opencode" {
			return writeProgram(reader, program)
		}
	}
}

// unpackZip is unpackTarGz for a .zip.
func unpackZip(archive string, program string) error {
	var reader *zip.ReadCloser
	var err error
	reader, err = zip.OpenReader(archive)
	if err != nil {
		return err
	}
	defer reader.Close()
	var entry *zip.File
	for _, entry = range reader.File {
		if !entry.Mode().IsRegular() || path.Clean(entry.Name) != "opencode" {
			continue
		}
		var opened io.ReadCloser
		opened, err = entry.Open()
		if err != nil {
			return err
		}
		err = writeProgram(opened, program)
		var closeError error = opened.Close()
		if err == nil {
			err = closeError
		}
		return err
	}
	return errors.New("it holds no opencode program")
}

// writeProgram writes what reader holds to program, runnable by its owner
// alone, bounded by largestProgram.
func writeProgram(reader io.Reader, program string) error {
	var file *os.File
	var err error
	file, err = os.OpenFile(program, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	var written int64
	written, err = io.Copy(file, io.LimitReader(reader, largestProgram+1))
	var closeError error = file.Close()
	if err == nil {
		err = closeError
	}
	if err == nil && written > largestProgram {
		err = fmt.Errorf("its program is larger than %d bytes", largestProgram)
	}
	return err
}

// byVersion sorts versions such as 2.5.1 by their numbers.
type byVersion []string

// Len is how many versions there are.
func (versions byVersion) Len() int { return len(versions) }

// Swap swaps two versions.
func (versions byVersion) Swap(first, second int) {
	versions[first], versions[second] = versions[second], versions[first]
}

// Less orders two versions by their numbers.
func (versions byVersion) Less(first, second int) bool {
	var left, right []string = strings.Split(versions[first], "."), strings.Split(versions[second], ".")
	var index int
	for index = 0; index < len(left) && index < len(right); index++ {
		if len(left[index]) != len(right[index]) {
			return len(left[index]) < len(right[index])
		}
		if left[index] != right[index] {
			return left[index] < right[index]
		}
	}
	return len(left) < len(right)
}
