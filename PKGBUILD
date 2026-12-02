# Maintainer: hjalves
pkgname=rtterm
pkgver=0.2.0
pkgrel=1
pkgdesc="Terminal-only server for rtty devices: their terminal in your own terminal, no web interface"
arch=('x86_64' 'aarch64' 'armv7h')
url="https://github.com/hjalves/rtterm"
license=('custom:unlicensed')
depends=('glibc')
makedepends=('go' 'git')
install=rtterm.install
source=("git+https://github.com/hjalves/rtterm.git#tag=v$pkgver")
sha256sums=('SKIP')

prepare() {
  cd "$pkgname"
  export GOPATH="$srcdir/gopath" GOFLAGS="-modcacherw"
  go mod download
}

build() {
  cd "$pkgname"
  export GOPATH="$srcdir/gopath"
  export CGO_CPPFLAGS="$CPPFLAGS" CGO_CFLAGS="$CFLAGS" CGO_CXXFLAGS="$CXXFLAGS" CGO_LDFLAGS="$LDFLAGS"
  export GOFLAGS="-buildmode=pie -trimpath -mod=readonly -modcacherw"
  go build -ldflags "-linkmode=external" -o rtterm .
}

check() {
  cd "$pkgname"
  export GOPATH="$srcdir/gopath"
  go vet ./...
}

package() {
  cd "$pkgname"
  install -Dm755 rtterm          "$pkgdir/usr/bin/rtterm"
  install -Dm644 rtterm.service  "$pkgdir/usr/lib/systemd/system/rtterm.service"
  install -Dm644 rtterm.sysusers "$pkgdir/usr/lib/sysusers.d/rtterm.conf"
  install -Dm644 README.md       "$pkgdir/usr/share/doc/rtterm/README.md"
}
