// electron-builder `beforePack` hook: publish a macOS Darwin kernel floor in
// the update metadata (`latest-mac.yml` / `latest-x64-mac.yml`) so older macOS
// installs skip updates they cannot launch.
//
// Darwin 22 = macOS 13 Ventura. Do NOT write "13.0.0": electron-updater
// compares `minimumSystemVersion` against `os.release()` (the Darwin kernel
// version), not the marketing version.
const MAC_UPDATE_MIN_DARWIN_VERSION = "22.0.0";

function applyMacUpdateFloor(context) {
  if (context.electronPlatformName !== "darwin") return;
  const options =
    context.packager && context.packager.platformSpecificBuildOptions;
  if (options == null || typeof options !== "object") {
    throw new Error(
      "[mac-update-floor] packager.platformSpecificBuildOptions is unavailable; " +
        "cannot publish minimumSystemVersion",
    );
  }
  options.releaseInfo = {
    ...(options.releaseInfo || {}),
    minimumSystemVersion: MAC_UPDATE_MIN_DARWIN_VERSION,
  };
}

module.exports = applyMacUpdateFloor;
module.exports.default = applyMacUpdateFloor;
module.exports.applyMacUpdateFloor = applyMacUpdateFloor;
module.exports.MAC_UPDATE_MIN_DARWIN_VERSION = MAC_UPDATE_MIN_DARWIN_VERSION;
