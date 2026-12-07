#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "${BASH_SOURCE[0]}")/../.."

version=0.0.0
release="0.${GITHUB_RUN_NUMBER:-1}"
if [[ ${GITHUB_REF_TYPE:-} == tag ]]; then
    version="${GITHUB_REF_NAME#v}"
    release=1
fi
if [[ ! $version =~ ^[0-9]+\.[0-9]+\.[0-9]+(-[a-zA-Z0-9]+([.-][a-zA-Z0-9]+)*)?$ ]]; then
    echo "Expected a release tag like v1.2.3 or v1.2.3-rc.1." >&2
    exit 1
fi
# RPM uses a tilde to sort prereleases before their stable version.
version="${version/-/\~}"
version="${version//-/.}"

wails_version="$(go list -m -f '{{.Version}}' github.com/wailsapp/wails/v2)"
go install "github.com/wailsapp/wails/v2/cmd/wails@$wails_version"
go_bin="$(go env GOBIN)"
go_bin="${go_bin:-$(go env GOPATH)/bin}"

npm ci --prefix ha-ui
npm ci --prefix frontend

# Wails compiles the Go module to generate bindings before building the frontend.
mkdir -p frontend/dist
touch frontend/dist/.gitkeep
"$go_bin/wails" generate module
npm run build --prefix frontend
"$go_bin/wails" build -m -s -skipbindings

rpm_root="$(mktemp -d)"
trap 'rm -rf "$rpm_root"' EXIT
mkdir -p "$rpm_root/SOURCES" build/bin/rpm
install -m 0755 build/bin/MatchCoreArenaClient "$rpm_root/SOURCES/matchcorearena-client"
install -m 0644 LICENSE packaging/rpm/matchcorearena-client.desktop "$rpm_root/SOURCES/"
desktop-file-validate "$rpm_root/SOURCES/matchcorearena-client.desktop"

rpmbuild -bb packaging/rpm/matchcorearena-client.spec \
    --define "_topdir $rpm_root" \
    --define "app_version $version" \
    --define "app_release $release"

package=("$rpm_root"/RPMS/*/matchcorearena-client-*.rpm)
rpm --checksig --nosignature "${package[@]}"
rpm -qpl "${package[@]}"
cp "${package[@]}" build/bin/rpm/
