#!/usr/bin/env sh
# Remove these dotfiles from a non-NixOS Linux machine:
#
#   curl -fsSL https://raw.githubusercontent.com/micanis/dotfiles/main/bootstrap/uninstall.sh | sh
#
# Removes every file and package Home Manager installed, puts back the files
# it moved aside (*.before-home-manager), and deletes the checkout. Nix itself
# stays unless --nix is given. macOS and NixOS are not supported.
#
# Environment:
#   DOTFILES_DIR   checkout path   (default: ~/.local/share/dotfiles)
# Options:
#   --nix          also uninstall Nix (/nix/nix-installer uninstall)
#   --yes          do not ask for confirmation
set -eu

target_dir="${DOTFILES_DIR:-$HOME/.local/share/dotfiles}"
backup_ext="before-home-manager"
remove_nix=false
assume_yes=false

die() {
  echo "error: $*" >&2
  exit 1
}

for arg in "$@"; do
  case "$arg" in
    --nix) remove_nix=true ;;
    --yes) assume_yes=true ;;
    *) die "usage: $0 [--nix] [--yes]" ;;
  esac
done

case "$(uname -s)" in
  Linux) ;;
  Darwin) die "macOS is not supported. nix-darwin provides darwin-uninstaller for its part." ;;
  *) die "unsupported system: $(uname -s)" ;;
esac
[ -e /etc/NIXOS ] && die "NixOS is not supported. Remove the configuration from /etc/nixos instead."

# Running from a checkout uses that checkout, as install.sh does.
script_dir=$(CDPATH= cd -- "$(dirname "$0")" && pwd)
if [ -f "$script_dir/uninstall.sh" ] && [ -f "$script_dir/../flake.nix" ]; then
  target_dir=$(CDPATH= cd -- "$script_dir/.." && pwd)
fi
[ -f "$target_dir/flake.nix" ] || die "$target_dir is not a dotfiles checkout. Set DOTFILES_DIR."
command -v nix >/dev/null 2>&1 || die "nix is not available, so Home Manager cannot be removed."

# A login shell from the Nix profile would stop working after this script.
login_shell=$(getent passwd "$(id -un)" | cut -d: -f7)
case "$login_shell" in
  /nix/* | "$HOME"/.nix-profile/* | "$HOME"/.local/state/nix/*)
    die "the login shell is $login_shell. Run 'chsh -s /bin/bash' first."
    ;;
esac

backups=$(find "$HOME" -xdev -name "*.$backup_ext" -not -path "$HOME/.cache/*" 2>/dev/null || true)

echo "This will:"
echo "  - remove every file and package installed by Home Manager"
if [ -n "$backups" ]; then
  echo "  - restore these files:"
  echo "$backups" | sed "s|^|      |; s|\.$backup_ext\$||"
fi
echo "  - delete $target_dir"
if [ "$remove_nix" = true ]; then
  echo "  - uninstall Nix and delete /nix"
fi

if [ "$assume_yes" != true ]; then
  # stdin is the script itself when piped from curl.
  [ -r /dev/tty ] || die "no terminal to confirm on. Rerun with --yes."
  printf "Continue? [y/N] "
  read -r answer </dev/tty
  case "$answer" in
    y | Y) ;;
    *) echo "Aborted." && exit 1 ;;
  esac
fi

# Home Manager must target the actual account, as in linux.sh.
USER=$(id -un)
export USER
generation=$(cd "$target_dir" && nix --extra-experimental-features "nix-command flakes" \
  build --impure --no-link --print-out-paths ".#homeConfigurations.linux-uninstall.activationPackage")
"$generation/activate"

# Home Manager does not put back what it moved aside. Never overwrite a file
# that has appeared since.
if [ -n "$backups" ]; then
  echo "$backups" | while IFS= read -r backup; do
    original="${backup%."$backup_ext"}"
    if [ -e "$original" ] || [ -L "$original" ]; then
      echo "warning: $original exists; left $backup as is." >&2
    else
      mv "$backup" "$original"
    fi
  done
fi

cd /
rm -rf "$target_dir"

if [ "$remove_nix" = true ]; then
  [ -x /nix/nix-installer ] ||
    die "/nix/nix-installer not found. Nix was not installed by install.sh; remove it manually."
  /nix/nix-installer uninstall --no-confirm
else
  echo "Nix was kept. Run 'nix-collect-garbage -d' to free the store, or rerun with --nix next time."
fi

echo "Done. Open a new shell."
