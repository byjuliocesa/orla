#!/bin/sh
# Installs the latest Orla release on Linux: the binary in ~/.local/bin and a systemd user service
# listening on 127.0.0.1:4410 only. Run again, it replaces the binary and keeps the service file.
set -eu

REPO=https://github.com/byjuliocesa/orla
BIN="$HOME/.local/bin"
UNIT="$HOME/.config/systemd/user/orla.service"

die() {
  echo "orla: $*" >&2
  exit 1
}

# In a function, so a download of this script cut midway runs nothing.
main() {
  [ "$(uname -s)" = Linux ] || die "this installer is for Linux"
  [ "$(uname -m)" = x86_64 ] || die "releases are built for x86_64, and this is $(uname -m)"
  for c in curl tar sha256sum systemctl; do
    command -v "$c" >/dev/null || die "$c is missing"
  done

  # releases/latest redirects to the page of the release, whose name is the tag.
  tag=$(curl -fsSLI -o /dev/null -w '%{url_effective}' "$REPO/releases/latest")
  tag=${tag##*/}
  case $tag in v[0-9]*) ;; *) die "could not find the latest release" ;; esac
  name="orla-$tag-linux-amd64"

  mkdir -p "$BIN"
  # Beside the binary, so the last mv is atomic.
  tmp=$(mktemp -d "$BIN/.orla-install-XXXXXX")
  trap 'rm -rf "$tmp"' EXIT
  trap 'exit 1' HUP INT TERM

  echo "Downloading Orla $tag"
  curl -fsSL -o "$tmp/$name.tar.gz" "$REPO/releases/download/$tag/$name.tar.gz"
  curl -fsSL -o "$tmp/$name.tar.gz.sha256" "$REPO/releases/download/$tag/$name.tar.gz.sha256"
  (cd "$tmp" && sha256sum -c "$name.tar.gz.sha256" >/dev/null) || die "the download's sha256 does not match"
  tar -xzf "$tmp/$name.tar.gz" -C "$tmp" "$name/orla"
  chmod 755 "$tmp/$name/orla"
  mv -f "$tmp/$name/orla" "$BIN/orla"
  echo "Installed $BIN/orla"

  if [ ! -e "$UNIT" ]; then
    mkdir -p "$(dirname "$UNIT")"
    cat >"$UNIT" <<'UNIT_FILE'
[Unit]
Description=Orla, a workspace for AI agents

[Service]
ExecStart=%h/.local/bin/orla serve -addr 127.0.0.1:4410
Restart=always
RestartSec=5
# Time for the runs in progress to record how they ended.
TimeoutStopSec=30

[Install]
WantedBy=default.target
UNIT_FILE
  fi

  systemctl --user daemon-reload 2>/dev/null || die "no systemd user session here: log in as $(id -un) directly, not through su or sudo, then run: systemctl --user enable --now orla"
  if systemctl --user is-active --quiet orla; then
    # A restart would cut the runs in progress.
    echo "Orla is running the version before. When its runs are done: systemctl --user restart orla"
    return
  fi
  systemctl --user enable --now orla

  tries=0
  until curl -fsS -o /dev/null http://127.0.0.1:4410/health 2>/dev/null; do
    tries=$((tries + 1))
    [ "$tries" -lt 20 ] || die "Orla did not start. See why with: journalctl --user -u orla"
    sleep 0.5
  done
  echo "Open http://127.0.0.1:4410 and paste the token from: cat ~/.local/share/orla/token"
  if [ "$(loginctl show-user "$(id -un)" -p Linger --value 2>/dev/null)" != yes ]; then
    echo "To keep it running after you log out: loginctl enable-linger"
  fi
}

main
