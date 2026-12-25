#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")"
ios_dir="$PWD"
repo_dir="$(cd .. && pwd)"
sdk="${1:-iphoneos}"
case "$sdk" in
  iphoneos) arch=arm64; goarch=arm64; target=arm64-apple-ios17.0 ;;
  iphonesimulator)
    arch="$(uname -m)"
    case "$arch" in
      arm64) goarch=arm64 ;;
      x86_64) goarch=amd64 ;;
      *) echo "Unsupported simulator architecture: $arch" >&2; exit 1 ;;
    esac
    target="$arch-apple-ios17.0-simulator"
    ;;
  *) echo 'Usage: bash ios/prepare.sh [iphoneos|iphonesimulator]' >&2; exit 1 ;;
esac

mkdir -p "Native/$sdk" App/Licenses
cp "$repo_dir/"{LICENSE,GO-LICENSE.txt,SHA256-JS-LICENSE.txt,THIRD_PARTY_LICENSE.txt} App/Licenses/
sdk_root="$(xcrun --sdk "$sdk" --show-sdk-path)"
clang="$(xcrun --sdk "$sdk" --find clang)"
flags="-target $target -isysroot $sdk_root"
(
  cd "$repo_dir"
  env GOOS=ios GOARCH="$goarch" CGO_ENABLED=1 CC="$clang" \
    CGO_CFLAGS="$flags" CGO_LDFLAGS="$flags" \
    go build -mod=vendor -trimpath -buildmode=c-archive -o "$ios_dir/Native/$sdk/libLinDropNode.a" .
)
xcodegen generate --spec project.yml
