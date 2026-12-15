// The OpenCode release the provider installs when the machine has no OpenCode
// of its own (BotDevTeam's docs/opencode-harness-design.md §Installing OpenCode): one
// pinned version, with the SHA-256 of each asset the provider may download, so
// nothing unchecked is ever run.

package opencode

import "fmt"

// Release is a version of OpenCode and the SHA-256 of each of its assets
// the provider installs, by asset name.
type Release struct {
	Version   string
	Checksums map[string]string
}

// PinnedRelease is the OpenCode the provider installs: v2.5.1, its checksums
// those GitHub records for the release's assets, as its SHA256SUMS lists
// them.
var PinnedRelease Release = Release{Version: "2.5.1", Checksums: map[string]string{
	"opencode-linux-x64.tar.gz":   "44fb9fb3de611c98ea42a1f5b5fc016952044f69afafd392b86f867b64291def",
	"opencode-linux-arm64.tar.gz": "6afc1b953127381518082622e338aec53d4f11f4840d99c3123e3b8845f23372",
	"opencode-darwin-x64.zip":     "efc0f085c91830c1de26c9022b1e0f4e620695a66f0ff4dc6070afa0236d14a2",
	"opencode-darwin-arm64.zip":   "f24bb17c7176a9064827b5098d953583aed4df89b01432ae99abfe3e6068e5ca",
}}

// releaseRepository is the GitHub repository OpenCode's releases are
// published in.
const releaseRepository string = "anomalyco/opencode"

// AssetName is the release asset holding OpenCode for system and
// architecture, as Go names them: a .tar.gz on Linux, a .zip on a Mac. An
// error for any other machine, which the provider installs no OpenCode on.
func AssetName(system string, architecture string) (string, error) {
	var names map[string]string = map[string]string{"amd64": "x64", "arm64": "arm64"}
	var arch string = names[architecture]
	switch {
	case arch == "":
	case system == "linux":
		return "opencode-linux-" + arch + ".tar.gz", nil
	case system == "darwin":
		return "opencode-darwin-" + arch + ".zip", nil
	}
	return "", fmt.Errorf("botkit installs OpenCode on Linux and macOS, on x64 or arm64, not on %s/%s: install it yourself", system, architecture)
}
