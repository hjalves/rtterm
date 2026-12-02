#!/bin/sh
# Builds a Debian/Ubuntu package of rtterm from a release tag.
#   packaging/deb/build-deb.sh [TAG] [ARCH]     defaults: newest tag, amd64 (also arm64, armhf)
# Needs go, git and dpkg-deb. Output: rtterm_VERSION-1_ARCH.deb in the current directory.
# The package installs the binary, rtterm.service and the rtterm user (sysusers.d), and
# creates /etc/rtterm/token on first install. It doesn't enable or start the service.
set -eu
HERE=$(cd "$(dirname "$0")" && pwd)
REPO=$(cd "$HERE/../.." && pwd)
TAG=${1:-$(git -C "$REPO" describe --tags --abbrev=0)}
ARCH=${2:-amd64}
VERSION=${TAG#v}
case $ARCH in
	amd64) GOARCH=amd64 ;; arm64) GOARCH=arm64 ;; armhf) GOARCH=arm GOARM=7; export GOARM ;;
	*) echo "unknown architecture: $ARCH" >&2; exit 1 ;;
esac
OUT=$PWD/rtterm_${VERSION}-1_${ARCH}.deb
WORK=$(mktemp -d)
trap 'chmod -R u+w "$WORK"; rm -rf "$WORK"' EXIT

git -C "$REPO" archive --prefix=src/ "$TAG" | tar -x -C "$WORK"
(cd "$WORK/src" && CGO_ENABLED=0 GOOS=linux GOARCH=$GOARCH GOFLAGS=-modcacherw GOPATH="$WORK/gopath" \
	go build -trimpath -ldflags="-s -w" -o "$WORK/rtterm" .)

R=$WORK/root
install -Dm755 "$WORK/rtterm" "$R/usr/bin/rtterm"
install -Dm644 "$WORK/src/rtterm.service" "$R/usr/lib/systemd/system/rtterm.service"
install -Dm644 "$WORK/src/rtterm.sysusers" "$R/usr/lib/sysusers.d/rtterm.conf"
install -Dm644 "$WORK/src/README.md" "$R/usr/share/doc/rtterm/README.md"
install -d "$R/DEBIAN"
for s in postinst prerm postrm; do install -m755 "$HERE/$s" "$R/DEBIAN/$s"; done
cat > "$R/DEBIAN/control" <<CONTROL
Package: rtterm
Version: ${VERSION}-1
Architecture: $ARCH
Maintainer: hjalves
Depends: systemd
Section: net
Priority: optional
Installed-Size: $(du -ks "$R/usr" | cut -f1)
Homepage: https://github.com/hjalves/rtterm
Description: terminal-only server for rtty devices
 rtty devices connect to rtterm over TCP; rtterm list and rtterm connect
 give you their terminal in your own terminal, over SSH, with no web
 interface.
CONTROL
dpkg-deb --root-owner-group --build "$R" "$OUT" >/dev/null
echo "$OUT"
