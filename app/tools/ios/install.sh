#!/bin/bash
set -euo pipefail
cd "$(dirname "$0")/../.."
app=$PWD
if [[ -f .mygo/ios.env ]]; then
    source .mygo/ios.env
fi
mode=${1:-install}
case "$mode" in
    build|install|refresh) ;;
    *) echo "Usage: $0 [build|install|refresh]" >&2; exit 2 ;;
esac
if [[ $mode != build ]]; then
    : "${IOS_DEVICE:?Set IOS_DEVICE in app/.mygo/ios.env to the iPhone UDID}"
fi

# Stage beside app so the go.mod replacement pointing to .. still resolves.
stage=$(mktemp -d "$app/../.picobot-ios.XXXXXX")
trap 'rm -rf "$stage"' EXIT
cp -R go.mod go.sum *.go internal locales resources mygo.json "$stage/"
cd "$stage"
bundle="$(plutil -extract identifier raw mygo.json).dev"
plutil -replace identifier -string "$bundle" mygo.json
plutil -replace name -string "PicoBot Dev" mygo.json
plutil -insert ios.distribution -string development mygo.json
if [[ -n ${IOS_TEAM:-} ]]; then
    plutil -insert ios.team -string "$IOS_TEAM" mygo.json
fi
plutil -convert json mygo.json

if [[ $mode == refresh ]]; then
    : "${IOS_TEAM:?Set IOS_TEAM in app/.mygo/ios.env to the Apple team ID}"
    mkdir Sign.xcodeproj
    cp "$app/tools/ios/Sign.xcodeproj/project.pbxproj" Sign.xcodeproj/
    xcodebuild -quiet -project Sign.xcodeproj -scheme Sign \
        -destination "platform=iOS,id=$IOS_DEVICE" -derivedDataPath "$stage/derived" \
        -allowProvisioningUpdates -allowProvisioningDeviceRegistration \
        DEVELOPMENT_TEAM="$IOS_TEAM" PRODUCT_BUNDLE_IDENTIFIER="$bundle" build
fi
GOFLAGS=-tags=goolm,picobot_personal go tool mygo build -platform ios
ipa=(dist/ios-arm64/*.ipa)
ditto -x -k "${ipa[0]}" .
product="Payload/PicoBot Dev.app"
codesign --verify --strict "$product"
out="$app/dist/ios-arm64"
mkdir -p "$out"
file=${ipa[0]##*/}
dest="$out/${file/#picobot-/picobot-dev-}"
cp "${ipa[0]}" "$dest"
echo "$dest"
security cms -D -i "$product/embedded.mobileprovision" | plutil -extract ExpirationDate raw -
if [[ $mode != build ]]; then
    xcrun devicectl device install app --device "$IOS_DEVICE" "$product"
    xcrun devicectl device process launch --device "$IOS_DEVICE" "$bundle"
fi
