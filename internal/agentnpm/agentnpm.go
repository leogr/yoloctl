// Package agentnpm names the managed install of a box agent's npm program.
//
// The npm package an agent profile names (npm_package) is installed into
// Prefix, owned by User, and only yoloctl updates it, as User. The box user can
// read and run it but not change it, so no folder npm searches while running a
// package's install script during an update is writable by the agent. Every
// other npm install (the npm feature, npm tools added as features, manual
// installs) keeps the box user's own prefix.
package agentnpm

import (
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"path"
	"regexp"
	"strings"
)

const (
	PiPackage                 = "@earendil-works/pi-coding-agent"
	PiCatalogLabel            = "io.yoloctl.agent.pi-bundled-models"
	PiAI                      = Prefix + "/lib/node_modules/" + PiPackage + "/node_modules/@earendil-works/pi-ai"
	PiProviderData            = PiAI + "/dist/providers/data/"
	CodexPackage              = "@openai/codex"
	CodexArtifact             = Prefix + "/share/yoloctl/codex-models.json"
	CodexCaptureManifest      = Prefix + "/share/yoloctl/codex-models-package.json"
	CodexCatalogLabel         = "io.yoloctl.agent.codex-bundled-models"
	CodexRequirementsLabel    = "io.yoloctl.agent.codex-requirements"
	CodexRequirementsEnv      = "YOLOCTL_CODEX_REQUIREMENTS"
	CodexDataFolder           = "model-resolution"
	CodexRequirementsOccupied = CodexRequirementsEnv + "=occupied"
	CodexRequirementsTooLarge = CodexRequirementsEnv + "=too-large"
	CodexRequirementsFile     = "requirements.toml"
	CodexRequirementsPath     = "/etc/codex/" + CodexRequirementsFile
	// Prefix is the npm global prefix of the agent's program.
	Prefix = "/opt/yoloctl/npm"
	// Bin is the folder placed first on the image PATH.
	Bin = Prefix + "/bin"
	// User owns Prefix and runs every install into it.
	User = "yoloctl-maint"
	// Home is User's private home: start folder, temporary files and npm
	// cache of the runtime update. Mode 0700.
	Home = "/var/lib/yoloctl-maint"
	// Cache is the npm cache of the runtime update.
	Cache = Home + "/.npm"
	// Shell keeps User from logging in.
	Shell = "/usr/sbin/nologin"
)

// PackageJSON is the installed package's manifest under Prefix, the file the
// installed version is read from.
func PackageJSON(pkg string) string {
	return packageFolder(Prefix, pkg) + "/package.json"
}

func packageFolder(prefix, pkg string) string { return prefix + "/lib/node_modules/" + pkg }

// Busy is all the install command prints, with status 0, when another install
// is running. A status of its own would not arrive: `nerdctl exec` ends with 1
// for every failure in the container.
const Busy = "yoloctl-npm-busy"

// installScript runs the npm command that follows its three arguments: the
// installed package's folder, its retiredFolder and the process folder.
//
// npm inherits the lock on User's home and holds it until it exits, also when
// its caller or this shell is gone. A second npm at that time could lose its
// result to the first one's rollback, so it does not start. An npm from before
// this lock holds none, so any other process of User counts as an install.
//
// An npm that was killed can leave both package folders, and every later
// install then fails with ENOTEMPTY: the retired one goes first. Without the
// installed one it is the only copy and stays.
//
// An image without flock runs npm alone.
const installScript = `busy() { echo ` + Busy + `; exit; }
folder=$1 retired=$2 proc=$3
shift 3
if command -v flock >/dev/null; then
	exec 9<"$HOME"
	flock -n 9 || busy
	for p in "$proc"/[0-9]*; do
		if [ -O "$p" ] && [ "$p" != "$proc/$$" ]; then busy; fi
	done
	if [ -d "$folder" ] && [ ! -L "$folder" ] && [ -d "$retired" ] && [ ! -L "$retired" ]; then
		rm -rf -- "$retired"
	fi
fi
"$@"`

// InstallCommand installs or updates pkg in Prefix. It runs as User, with Home
// as HOME.
func InstallCommand(pkg string) []string { return installCommand(Prefix, Cache, "/proc", pkg) }

func installCommand(prefix, cache, proc, pkg string) []string {
	folder := packageFolder(prefix, pkg)
	return []string{
		"sh", "-c", installScript, "npm-install", folder, retiredFolder(folder), proc,
		"npm", "install", "-g",
		// Skip both npmrc files the box user could write. npm rejects loading the
		// same path twice, so use a separate absent file under the container's /dev.
		"--userconfig=/dev/null",
		"--globalconfig=/dev/yoloctl-maintenance.npmrc",
		"--prefix=" + prefix,
		"--cache=" + cache,
		"--prefer-online",
		// A published name may start with "-"; "--" keeps it the package.
		"--",
		pkg + "@latest",
	}
}

var notAlphanumeric = regexp.MustCompile(`[^a-zA-Z0-9]+`)

// retiredFolder is where npm moves folder while it installs another version:
// beside it, named by npm's own rule (@npmcli/arborist lib/retire-path.js).
func retiredFolder(folder string) string {
	sum := sha1.Sum([]byte(folder))
	hash := notAlphanumeric.ReplaceAllString(base64.StdEncoding.EncodeToString(sum[:]), "")
	return path.Dir(folder) + "/." + path.Base(folder) + "-" + hash[:8]
}

// packageName accepts every name npm can publish or has published (legacy
// uppercase such as JSONStream and the special characters ~'!()* included):
// npm names are URL-safe, one optional "@scope/" apart, of any length an
// existing package may have. The image recipe single-quotes the name
// (ShellQuote) and both installs pass it after "--", so neither the shell nor
// npm reads it as anything else; outside this set nothing is an npm package.
var packageName = regexp.MustCompile(`^(@[A-Za-z0-9._~!*'()-]+/[A-Za-z0-9._~!*'()-]+|[A-Za-z0-9._~!*'()-]+)$`)

// ValidatePackage rejects a string that cannot be an npm registry package
// name, so it stays one data word wherever a recipe or argv carries it.
func ValidatePackage(pkg string) error {
	if !packageName.MatchString(pkg) {
		return fmt.Errorf("invalid npm package name %q: use a registry name such as my-cli or @scope/my-cli", pkg)
	}
	return nil
}

// ShellQuote returns s as one single-quoted POSIX shell word.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
