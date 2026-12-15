// Tests of installing OpenCode against a fake release server: the asset
// for this machine downloaded, checked against its SHA-256 and unpacked
// into devteam's folder; one whose checksum differs deleted and never run;
// the copies devteam installed found and the old ones removed (AC20;
// BotDevTeam's docs/opencode-harness-design.md §Installing OpenCode).

package opencode

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

// standInProgram is the `opencode` the fake release holds: it answers its
// version, and leaves a mark beside itself whenever it runs, so a test sees
// whether anything of a refused asset ran.
const standInProgram string = `#!/bin/sh
touch "$(dirname "$0")/../ran"
echo "opencode v9.9.9"
`

// tarGzAsset is a .tar.gz holding standInProgram as `opencode`, and an
// entry outside the folder it is unpacked in, which is never written.
func tarGzAsset(test *testing.T) []byte {
	test.Helper()
	var buffer bytes.Buffer
	var zipped *gzip.Writer = gzip.NewWriter(&buffer)
	var writer *tar.Writer = tar.NewWriter(zipped)
	var entries [][2]string = [][2]string{{"../escaped", "outside"}, {"opencode", standInProgram}}
	var entry [2]string
	for _, entry = range entries {
		var err error = writer.WriteHeader(&tar.Header{Name: entry[0], Mode: 0o755, Size: int64(len(entry[1])), Typeflag: tar.TypeReg})
		if err == nil {
			_, err = writer.Write([]byte(entry[1]))
		}
		if err != nil {
			test.Fatal(err)
		}
	}
	var err error = writer.Close()
	if err == nil {
		err = zipped.Close()
	}
	if err != nil {
		test.Fatal(err)
	}
	return buffer.Bytes()
}

// zipAsset is tarGzAsset as a .zip, as a Mac's asset is.
func zipAsset(test *testing.T) []byte {
	test.Helper()
	var buffer bytes.Buffer
	var writer *zip.Writer = zip.NewWriter(&buffer)
	var header *zip.FileHeader = &zip.FileHeader{Name: "opencode", Method: zip.Deflate}
	header.SetMode(0o755)
	var file io.Writer
	var err error
	file, err = writer.CreateHeader(header)
	if err == nil {
		_, err = file.Write([]byte(standInProgram))
	}
	if err == nil {
		err = writer.Close()
	}
	if err != nil {
		test.Fatal(err)
	}
	return buffer.Bytes()
}

// checksumOf is content's SHA-256, as a release lists it.
func checksumOf(content []byte) string {
	var sum [32]byte = sha256.Sum256(content)
	return hex.EncodeToString(sum[:])
}

// fakeRelease serves asset, named name, as OpenCode v9.9.9's release on
// GitHub serves it, counting the downloads.
func fakeRelease(test *testing.T, name string, asset []byte) (*httptest.Server, *atomic.Int32) {
	test.Helper()
	var downloads *atomic.Int32 = &atomic.Int32{}
	var serve http.HandlerFunc = func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path != "/anomalyco/opencode/releases/download/v9.9.9/"+name {
			http.NotFound(writer, request)
			return
		}
		downloads.Add(1)
		_, _ = writer.Write(asset)
	}
	var server *httptest.Server = httptest.NewServer(serve)
	test.Cleanup(server.Close)
	return server, downloads
}

// runProgram is what program answers --version.
func runProgram(test *testing.T, program string) string {
	test.Helper()
	var output []byte
	var err error
	output, err = exec.Command(program, "--version").Output()
	if err != nil {
		test.Fatalf("running %s: %v", program, err)
	}
	return strings.TrimSpace(string(output))
}

// TestInstallDownloadsChecksAndUnpacksThisMachinesAsset checks install
// downloads checks and unpacks this machines asset.
func TestInstallDownloadsChecksAndUnpacksThisMachinesAsset(test *testing.T) {
	var cases []struct {
		system string
		arch   string
		asset  string
		build  func(test *testing.T) []byte
	} = []struct {
		system string
		arch   string
		asset  string
		build  func(test *testing.T) []byte
	}{
		{"linux", "amd64", "opencode-linux-x64.tar.gz", tarGzAsset},
		{"linux", "arm64", "opencode-linux-arm64.tar.gz", tarGzAsset},
		{"darwin", "arm64", "opencode-darwin-arm64.zip", zipAsset},
		{"darwin", "amd64", "opencode-darwin-x64.zip", zipAsset},
	}
	var each struct {
		system string
		arch   string
		asset  string
		build  func(test *testing.T) []byte
	}
	for _, each = range cases {
		var asset []byte = each.build(test)
		var server *httptest.Server
		var downloads *atomic.Int32
		server, downloads = fakeRelease(test, each.asset, asset)
		var folder string = test.TempDir()
		var installer Installer = Installer{Folder: folder, DownloadAt: server.URL, System: each.system, Architecture: each.arch,
			Release: Release{Version: "9.9.9", Checksums: map[string]string{each.asset: checksumOf(asset)}}}
		var program string
		var err error
		program, err = installer.Install(context.Background())
		if err != nil {
			test.Fatalf("Install on %s/%s: %v", each.system, each.arch, err)
		}
		if program != ProgramIn(folder, "9.9.9") || program != filepath.Join(folder, "opencode", "9.9.9", "opencode") {
			test.Errorf("Install on %s/%s = %s; want opencode/9.9.9/opencode in devteam's folder", each.system, each.arch, program)
		}
		if runProgram(test, program) != "opencode v9.9.9" {
			test.Errorf("the program installed on %s/%s does not run as the release's", each.system, each.arch)
		}
		var information os.FileInfo
		information, err = os.Stat(program)
		if err != nil || information.Mode().Perm() != 0o700 {
			test.Errorf("the program's mode is %v, %v; want 0700, the owner's alone", information, err)
		}
		_, err = os.Stat(filepath.Join(folder, "opencode", "escaped"))
		if err == nil {
			test.Error("an archive entry outside the program was written")
		}
		_, err = installer.Install(context.Background())
		if err != nil || downloads.Load() != 1 {
			test.Errorf("installing again: %v, %d downloads; want nothing downloaded once it is there", err, downloads.Load())
		}
		var leftovers []string
		leftovers, _ = filepath.Glob(filepath.Join(folder, "opencode", ".*"))
		if len(leftovers) != 0 {
			test.Errorf("the install left %q behind", leftovers)
		}
	}
}

// TestAnAssetWhoseChecksumDiffersIsDeletedAndNeverRun checks an asset whose
// checksum differs is deleted and never run.
func TestAnAssetWhoseChecksumDiffersIsDeletedAndNeverRun(test *testing.T) {
	var asset []byte = tarGzAsset(test)
	var server *httptest.Server
	server, _ = fakeRelease(test, "opencode-linux-x64.tar.gz", asset)
	var folder string = test.TempDir()
	var wrong string = strings.Repeat("0", 64)
	var installer Installer = Installer{Folder: folder, DownloadAt: server.URL, System: "linux", Architecture: "amd64",
		Release: Release{Version: "9.9.9", Checksums: map[string]string{"opencode-linux-x64.tar.gz": wrong}}}
	var program string
	var err error
	program, err = installer.Install(context.Background())
	if err == nil || program != "" || !strings.Contains(err.Error(), "does not match its checksum") ||
		!strings.Contains(err.Error(), "deleted") {
		test.Fatalf("Install = %q, %v; want it refused as not matching its checksum, deleted", program, err)
	}
	var left []string
	left, _ = filepath.Glob(filepath.Join(folder, "opencode", "*"))
	var hidden []string
	hidden, _ = filepath.Glob(filepath.Join(folder, "opencode", ".*"))
	if len(left)+len(hidden) != 0 {
		test.Errorf("devteam's opencode folder holds %q %q; want the download deleted and nothing unpacked", left, hidden)
	}
	_, err = os.Stat(filepath.Join(folder, "ran"))
	if err == nil {
		test.Error("something of the refused asset ran")
	}
}

// TestADownloadGitHubRefusesOrAMachineWithNoAssetInstallsNothing checks a
// download GitHub refuses or a machine with no asset installs nothing.
func TestADownloadGitHubRefusesOrAMachineWithNoAssetInstallsNothing(test *testing.T) {
	var server *httptest.Server
	server, _ = fakeRelease(test, "opencode-linux-x64.tar.gz", tarGzAsset(test))
	var folder string = test.TempDir()
	var installer Installer = Installer{Folder: folder, DownloadAt: server.URL, System: "linux", Architecture: "arm64",
		Release: Release{Version: "9.9.9", Checksums: map[string]string{"opencode-linux-arm64.tar.gz": strings.Repeat("0", 64)}}}
	var err error
	_, err = installer.Install(context.Background())
	if err == nil || !strings.Contains(err.Error(), "404") {
		test.Errorf("Install with the asset missing: %v; want GitHub's answer named", err)
	}
	installer.System = "windows"
	_, err = installer.Install(context.Background())
	if err == nil || !strings.Contains(err.Error(), "install it yourself") {
		test.Errorf("Install on Windows: %v; want it refused", err)
	}
	installer.System, installer.Architecture = "linux", "amd64"
	_, err = installer.Install(context.Background())
	if err == nil || !strings.Contains(err.Error(), "no checksum") {
		test.Errorf("Install of an asset with no checksum carried: %v; want it refused", err)
	}
	_, err = os.Stat(ProgramIn(folder, "9.9.9"))
	if err == nil {
		test.Error("a program was installed")
	}
}

// TestThePinnedReleaseCarriesAChecksumForEachMachineDevteamInstallsOn
// checks the pinned release carries a checksum for each machine devteam
// installs on.
func TestThePinnedReleaseCarriesAChecksumForEachMachineDevteamInstallsOn(test *testing.T) {
	var sha256Hex *regexp.Regexp = regexp.MustCompile(`^[0-9a-f]{64}$`)
	var system string
	for _, system = range []string{"linux", "darwin"} {
		var arch string
		for _, arch = range []string{"amd64", "arm64"} {
			var asset string
			var err error
			asset, err = AssetName(system, arch)
			if err != nil {
				test.Fatalf("AssetName(%s, %s): %v", system, arch, err)
			}
			if !sha256Hex.MatchString(PinnedRelease.Checksums[asset]) {
				test.Errorf("the pinned release's checksum of %s is %q; want a SHA-256", asset, PinnedRelease.Checksums[asset])
			}
		}
	}
}

// TestTheCopiesDevteamInstalledAreFoundAndTheOldOnesRemovedOnceThePinnedOneIsThere
// checks the copies devteam installed are found and the old ones removed
// once the pinned one is there.
func TestTheCopiesDevteamInstalledAreFoundAndTheOldOnesRemovedOnceThePinnedOneIsThere(test *testing.T) {
	var folder string = test.TempDir()
	var place func(path string) = func(path string) {
		var err error = os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			err = os.WriteFile(path, []byte(standInProgram), 0o700)
		}
		if err != nil {
			test.Fatal(err)
		}
	}
	place(ProgramIn(folder, "2.4.0"))
	place(ProgramIn(folder, "2.10.0"))
	var session string = filepath.Join(folder, "opencode", "session-1")
	var err error = os.MkdirAll(session, 0o700)
	if err != nil {
		test.Fatal(err)
	}
	var want []string = []string{ProgramIn(folder, PinnedRelease.Version), ProgramIn(folder, "2.10.0"), ProgramIn(folder, "2.4.0")}
	if !slices.Equal(InstalledCopies(folder), want) {
		test.Errorf("InstalledCopies = %q; want %q, the pinned one first, then the newest", InstalledCopies(folder), want)
	}
	err = RemoveOtherVersions(folder, PinnedRelease.Version)
	if err != nil || len(installedVersions(folder)) != 2 {
		test.Errorf("RemoveOtherVersions without the pinned one: %v, %q left; want nothing removed", err, installedVersions(folder))
	}
	place(ProgramIn(folder, PinnedRelease.Version))
	err = RemoveOtherVersions(folder, PinnedRelease.Version)
	if err != nil || !slices.Equal(installedVersions(folder), []string{PinnedRelease.Version}) {
		test.Errorf("RemoveOtherVersions: %v, %q left; want the pinned version alone", err, installedVersions(folder))
	}
	_, err = os.Stat(session)
	if err != nil {
		test.Errorf("a session's folder was removed with the old versions: %v", err)
	}
}
